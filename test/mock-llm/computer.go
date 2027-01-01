package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
)

// computer passes connections on to the ports of its own localhost, for the runners that
// ask as runner/src/ports.rs says.
func computer(ports ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			fmt.Fprintln(w, strings.Join(ports, " "))
			return
		}
		if !slices.Contains(ports, r.URL.Port()) {
			http.Error(w, "nobody has chosen the port", http.StatusForbidden)
			return
		}
		there, err := net.Dial("tcp", "localhost:"+r.URL.Port())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer there.Close()
		here, read, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer here.Close()
		io.WriteString(here, "HTTP/1.1 200 OK\r\n\r\n")
		go func() {
			io.Copy(there, read)
			there.(*net.TCPConn).CloseWrite()
		}()
		io.Copy(here, there)
	})
}

// greeted accepts connections that begin with a hello of TLS, without it.
type greeted struct{ net.Listener }

func (g greeted) Accept() (net.Conn, error) {
	conn, err := g.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &afterHello{Conn: conn, read: bufio.NewReader(conn)}, nil
}

// afterHello is a connection whose first record of TLS is thrown away: a type, a version,
// and the length of what follows, which has two bytes.
type afterHello struct {
	net.Conn
	read *bufio.Reader
	past bool
}

func (a *afterHello) Read(into []byte) (int, error) {
	if !a.past {
		head := make([]byte, 5)
		if _, err := io.ReadFull(a.read, head); err != nil {
			return 0, err
		}
		if _, err := a.read.Discard(int(head[3])<<8 | int(head[4])); err != nil {
			return 0, err
		}
		a.past = true
	}
	return a.read.Read(into)
}
