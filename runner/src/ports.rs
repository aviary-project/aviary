//! The ports of the computer at which a person works, for an installation on
//! that computer. What runs in the sandbox, such as a command of the agent or
//! a stdio MCP server, finds at localhost what listens at the computer's: the
//! runner listens at the same ports, and passes the connections on. A server
//! of the sandbox goes first.
//!
//! The connections go to a relay on the computer's side. Substrate's egress
//! gateway passes on only HTTP and TLS, and TLS to an allowed host unread, so
//! each begins with a hello of TLS: five bytes, of which the last two are the
//! length of what follows them. The relay throws away that much and no more,
//! since the rest can come with it. Nothing is encrypted: the rest is HTTP/1.1.
//!
//! - GET /ports is answered with 200 and the ports that there are now, separated
//!   by spaces: those that the person has chosen and at which something listens,
//!   at 127.0.0.1 or ::1. There may be none, also because the relay does not
//!   know. The runner asks every two seconds on the same connection, and waits
//!   ten for an answer. Port 80 is the runner's own in the sandbox, which it
//!   cannot pass on.
//! - CONNECT localhost:PORT is answered with 200, and is a connection to the
//!   port from there on. Either side learns when the other closes. The answer is
//!   403 if nobody has chosen the port, and 502 if nothing listens there.
//!
//! The relay cannot tell who asks, so nothing but the sandboxes may reach it.
//! It also answers the runners of earlier releases so: a sandbox in which
//! something goes on wakes with the runner that it had.

use std::collections::{BTreeMap, BTreeSet};
use std::env;
use std::error::Error;
use std::io;
use std::net::{Ipv4Addr, Ipv6Addr};
use std::sync::Arc;
use std::time::Duration;

use http_body_util::{BodyExt, Empty};
use hyper::body::{Bytes, Incoming};
use hyper::client::conn::http1::{SendRequest, handshake};
use hyper::header::HOST;
use hyper::{Request, Response, StatusCode};
use hyper_util::rt::TokioIo;
use tokio::io::{AsyncWriteExt, copy_bidirectional};
use tokio::net::{TcpListener, TcpStream};
use tokio::time::{sleep, timeout};
use tokio_util::sync::{CancellationToken, DropGuard};

use crate::turn::Runner;

/// Names where the relay listens, as host:port.
const COMPUTER: &str = "AVIARY_COMPUTER";

/// How often the relay is asked for the ports, and a port is tried that
/// something else in the sandbox has.
const EVERY: Duration = Duration::from_secs(2);

/// How long the relay has to answer.
const ANSWERS: Duration = Duration::from_secs(10);

type Failed = Box<dyn Error + Send + Sync>;
type Relay = SendRequest<Empty<Bytes>>;

/// Passes the ports of the computer on, if the installation is on one.
pub(crate) fn share(runner: &Arc<Runner>) {
    if let Ok(computer) = env::var(COMPUTER) {
        let runner = Arc::clone(runner);
        let work = async move || runner.wait_for_work().await;
        tokio::spawn(follow(computer.into(), work));
    }
}

/// Listens at the ports that the relay tells. It is asked only while there is
/// work: a sandbox wakes with what its last turn could reach, and a new one
/// with nothing, which the Supervisor changes just before it gives a turn. If
/// the sandbox reached out before, Substrate would go by that for seconds.
async fn follow(computer: Arc<str>, work: impl AsyncFn()) {
    let mut relay = None;
    let mut listening: BTreeMap<u16, DropGuard> = BTreeMap::new();
    loop {
        work().await;
        match list(&mut relay, &computer).await {
            Ok(ports) => {
                listening.retain(|port, _| ports.contains(port));
                for port in ports {
                    if !listening.contains_key(&port)
                        && let Ok(listens) = listen(port, &computer).await
                    {
                        listening.insert(port, listens);
                    }
                }
            }
            // The ports stay. The relay decides on each connection anyway.
            Err(error) => eprintln!("ask for the ports of the computer: {error}"),
        }
        sleep(EVERY).await;
    }
}

/// Returns the ports that there are now.
async fn list(kept: &mut Option<Relay>, computer: &str) -> Result<BTreeSet<u16>, Failed> {
    timeout(ANSWERS, async {
        // A sandbox loses its connections when it falls asleep.
        let mut relay = match kept.take() {
            Some(relay) if relay.is_ready() => relay,
            _ => reach(computer).await?,
        };
        let asked = Request::get("/ports").header(HOST, "localhost");
        let answer = done(relay.send_request(asked.body(Empty::new())?).await?)?;
        let told = answer.into_body().collect().await?.to_bytes();
        *kept = Some(relay);
        let ports = str::from_utf8(&told)?.split_whitespace();
        Ok(ports.map(str::parse).collect::<Result<_, _>>()?)
    })
    .await?
}

/// Listens at the port until the guard is dropped.
async fn listen(port: u16, computer: &Arc<str>) -> io::Result<DropGuard> {
    // In gVisor, a server that listens at 127.0.0.1 alone still gets the port
    // and the connections that come there.
    let listener = TcpListener::bind((Ipv4Addr::UNSPECIFIED, port)).await?;
    let stop = CancellationToken::new();
    let accepting = accept(listener, port, computer.clone());
    tokio::spawn(stop.clone().run_until_cancelled_owned(accepting));
    Ok(stop.drop_guard())
}

/// Passes the connections to the port on.
async fn accept(listener: TcpListener, port: u16, computer: Arc<str>) {
    loop {
        let Ok((here, _)) = listener.accept().await else {
            // Such as for running out of descriptors, which may pass.
            sleep(Duration::from_millis(100)).await;
            continue;
        };
        // Substrate can bring connections into the sandbox at any port. Those
        // are not for the computer.
        if here.local_addr().is_ok_and(|at| at.ip().is_loopback()) {
            let computer = computer.clone();
            tokio::spawn(async move {
                if let Err(error) = pass(here, port, &computer).await {
                    eprintln!("port {port} of the computer: {error}");
                }
            });
        }
    }
}

/// Passes the connection on to the port of the computer, or to a server of the
/// sandbox that listens at ::1 alone, where the runner does not.
async fn pass(mut here: TcpStream, port: u16, computer: &str) -> Result<(), Failed> {
    if let Ok(mut server) = TcpStream::connect((Ipv6Addr::LOCALHOST, port)).await {
        let _ = copy_bidirectional(&mut here, &mut server).await;
        return Ok(());
    }
    let there = timeout(ANSWERS, async {
        let at = format!("localhost:{port}");
        let asked = Request::connect(&at).header(HOST, &at).body(Empty::new())?;
        let answer = done(reach(computer).await?.send_request(asked).await?)?;
        Ok::<_, Failed>(hyper::upgrade::on(answer).await?)
    });
    // Whichever end closes, the other learns of it.
    let _ = copy_bidirectional(&mut here, &mut TokioIo::new(there.await??)).await;
    Ok(())
}

/// Returns the answer if the relay does as asked.
fn done(answer: Response<Incoming>) -> Result<Response<Incoming>, Failed> {
    match answer.status() {
        StatusCode::OK => Ok(answer),
        status => Err(format!("the relay answers {status}").into()),
    }
}

/// Connects to the relay.
async fn reach(computer: &str) -> Result<Relay, Failed> {
    let mut relay = TcpStream::connect(computer).await?;
    relay.set_nodelay(true)?;
    let host = computer.rsplit_once(':').map_or(computer, |(host, _)| host);
    relay.write_all(&hello(host)).await?;
    let (sender, connection) = handshake(TokioIo::new(relay)).await?;
    tokio::spawn(connection.with_upgrades());
    Ok(sender)
}

/// Returns the hello with which a client of TLS 1.2 begins, for the host.
fn hello(host: &str) -> Vec<u8> {
    // The parts of a hello each have their length before them.
    let sized = |content: &[u8]| [&(content.len() as u16).to_be_bytes(), content].concat();
    let name = [&[0][..], &sized(host.as_bytes())].concat();
    let extension = [&[0, 0][..], &sized(&sized(&name))].concat();
    let body = [
        // The version, a random number, no session, one cipher suite, no
        // compression, and the name as the only extension.
        &[3, 3][..],
        &[0; 32],
        &[0],
        &sized(&[0xc0, 0x2f]),
        &[1, 0],
        &sized(&extension),
    ]
    .concat();
    let handshake = [&[1, 0][..], &sized(&body)].concat();
    [&[22, 3, 1][..], &sized(&handshake)].concat()
}

#[cfg(test)]
mod tests {
    use std::net::{SocketAddr, UdpSocket};

    use tokio::io::{AsyncBufReadExt, AsyncReadExt, BufReader};
    use tokio::task::JoinHandle;
    use tokio::time::{pause, resume};

    use super::*;

    /// A relay, which the test answers for, and a port that is free.
    struct Computer {
        listener: TcpListener,
        port: u16,
        following: JoinHandle<()>,
    }

    impl Drop for Computer {
        fn drop(&mut self) {
            self.following.abort();
        }
    }

    impl Computer {
        async fn new() -> Self {
            let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).await.unwrap();
            let free = TcpListener::bind((Ipv4Addr::UNSPECIFIED, 0)).await.unwrap();
            let at = listener.local_addr().unwrap().to_string();
            Self {
                listener,
                port: free.local_addr().unwrap().port(),
                following: tokio::spawn(follow(at.into(), async || {})),
            }
        }

        /// Takes the next connection of the runner, without its hello.
        async fn next(&self) -> BufReader<TcpStream> {
            soon(async {
                let mut runner = BufReader::new(self.listener.accept().await.unwrap().0);
                let mut record = [0; 5];
                runner.read_exact(&mut record).await.unwrap();
                assert_eq!(record[..3], [22, 3, 1]);
                let mut hello = vec![0; u16::from_be_bytes([record[3], record[4]]).into()];
                runner.read_exact(&mut hello).await.unwrap();
                runner
            })
            .await
        }
    }

    /// Fails a test rather than have it wait for good.
    async fn soon<T>(comes: impl Future<Output = T>) -> T {
        let comes = timeout(Duration::from_secs(30), comes);
        comes.await.expect("it does not come")
    }

    /// Reads a request, and returns its first line.
    async fn asked(runner: &mut BufReader<TcpStream>) -> String {
        let mut head = String::new();
        while !head.ends_with("\r\n\r\n") {
            let read = soon(runner.read_line(&mut head)).await;
            assert_ne!(read.unwrap(), 0, "{head}");
        }
        head.lines().next().unwrap().to_owned()
    }

    /// Answers a question for the ports with the list.
    async fn tell(runner: &mut BufReader<TcpStream>, list: &str) {
        let length = list.len();
        let answer = format!("HTTP/1.1 200 OK\r\nContent-Length: {length}\r\n\r\n{list}");
        runner.write_all(answer.as_bytes()).await.unwrap();
    }

    /// Connects to the port once something listens there.
    async fn at(port: u16) -> TcpStream {
        soon(async {
            loop {
                match TcpStream::connect((Ipv4Addr::LOCALHOST, port)).await {
                    Ok(here) => return here,
                    Err(_) => sleep(Duration::from_millis(10)).await,
                }
            }
        })
        .await
    }

    /// Returns what the connection says until it ends.
    async fn said(mut here: TcpStream) -> String {
        let mut said = String::new();
        let _ = soon(here.read_to_string(&mut said)).await;
        said
    }

    /// Says something to who connects to the server next.
    async fn greet(server: &TcpListener, words: &str) {
        let (mut connection, _) = soon(server.accept()).await.unwrap();
        connection.write_all(words.as_bytes()).await.unwrap();
    }

    const CONNECTED: &[u8] = b"HTTP/1.1 200 OK\r\n\r\n";

    #[tokio::test]
    async fn a_port_of_the_computer_is_there_while_the_relay_tells_it() {
        let computer = Computer::new().await;
        let port = computer.port;
        let mut lists = computer.next().await;
        assert_eq!(asked(&mut lists).await, "GET /ports HTTP/1.1");
        tell(&mut lists, &port.to_string()).await;
        let mut here = at(port).await;
        let mut there = computer.next().await;
        let connect = format!("CONNECT localhost:{port} HTTP/1.1");
        assert_eq!(asked(&mut there).await, connect);
        there.write_all(CONNECTED).await.unwrap();
        here.write_all(b"ping").await.unwrap();
        let mut ping = [0; 4];
        there.read_exact(&mut ping).await.unwrap();
        assert_eq!(&ping, b"ping");

        // What is connected goes on without the port.
        asked(&mut lists).await;
        tell(&mut lists, "").await;
        let gone = async || {
            TcpStream::connect((Ipv4Addr::LOCALHOST, port))
                .await
                .is_err()
        };
        soon(async {
            while !gone().await {
                sleep(Duration::from_millis(10)).await;
            }
        })
        .await;
        there.write_all(b"pong").await.unwrap();
        drop(there);
        assert_eq!(said(here).await, "pong");
    }

    /// A sandbox wakes with its connections cut, and what goes on in it may use
    /// a port at once.
    #[tokio::test]
    async fn the_ports_stay_while_the_relay_is_asked_again() {
        let computer = Computer::new().await;
        let port = computer.port;
        let mut lists = computer.next().await;
        asked(&mut lists).await;
        tell(&mut lists, &port.to_string()).await;
        drop(at(port).await);
        asked(&mut computer.next().await).await;
        drop(lists);
        let mut again = computer.next().await;
        assert_eq!(asked(&mut again).await, "GET /ports HTTP/1.1");
        // The relay has not answered yet.
        let here = at(port).await;
        let mut there = computer.next().await;
        asked(&mut there).await;
        there.write_all(CONNECTED).await.unwrap();
        there.write_all(b"still here").await.unwrap();
        drop(there);
        assert_eq!(said(here).await, "still here");
    }

    #[tokio::test]
    async fn a_relay_that_does_not_answer_is_asked_on_another_connection() {
        let computer = Computer::new().await;
        let mut lists = computer.next().await;
        asked(&mut lists).await;
        // The clock leaps to the next question.
        pause();
        sleep(ANSWERS + EVERY).await;
        resume();
        asked(&mut computer.next().await).await;
    }

    #[tokio::test]
    async fn a_server_of_the_sandbox_goes_first() {
        let computer = Computer::new().await;
        let port = computer.port;
        let first = TcpListener::bind((Ipv4Addr::UNSPECIFIED, port));
        let first = first.await.unwrap();
        let mut lists = computer.next().await;
        asked(&mut lists).await;
        tell(&mut lists, &port.to_string()).await;
        // Once it asks again, the runner has tried the port.
        asked(&mut lists).await;
        let here = at(port).await;
        greet(&first, "first").await;
        assert_eq!(said(here).await, "first");
        drop(first);
        tell(&mut lists, &port.to_string()).await;
        let here = at(port).await;
        let mut there = computer.next().await;
        asked(&mut there).await;
        there.write_all(CONNECTED).await.unwrap();
        there.write_all(b"the computer").await.unwrap();
        drop(there);
        assert_eq!(said(here).await, "the computer");

        // One at ::1 alone has the port beside the runner.
        if let Ok(beside) = TcpListener::bind((Ipv6Addr::LOCALHOST, port)).await {
            let here = at(port).await;
            greet(&beside, "beside").await;
            assert_eq!(said(here).await, "beside");
        }
    }

    /// Nobody outside of the sandbox reaches the computer through it.
    #[tokio::test]
    async fn only_the_sandbox_itself_reaches_the_computer() {
        let computer = Computer::new().await;
        let mut lists = computer.next().await;
        asked(&mut lists).await;
        tell(&mut lists, &computer.port.to_string()).await;
        drop(at(computer.port).await);
        asked(&mut computer.next().await).await;
        // The address of this machine to others, if it has one. No packet is sent.
        let socket = UdpSocket::bind((Ipv4Addr::UNSPECIFIED, 0)).unwrap();
        if socket.connect((Ipv4Addr::new(192, 0, 2, 1), 9)).is_err() {
            return;
        }
        let outside = SocketAddr::new(socket.local_addr().unwrap().ip(), computer.port);
        let here = TcpStream::connect(outside).await.unwrap();
        tokio::select! {
            said = said(here) => assert_eq!(said, ""),
            _ = computer.next() => panic!("the computer is asked for {outside}"),
        }
    }

    #[tokio::test]
    async fn a_port_that_the_relay_refuses_ends_the_connection() {
        let computer = Computer::new().await;
        let mut lists = computer.next().await;
        asked(&mut lists).await;
        tell(&mut lists, &computer.port.to_string()).await;
        let here = at(computer.port).await;
        let mut there = computer.next().await;
        asked(&mut there).await;
        there
            .write_all(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
            .await
            .unwrap();
        assert_eq!(said(here).await, "");
    }
}
