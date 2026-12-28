import {
  type ErrorComponentProps,
  Link,
  Navigate,
  Outlet,
  useRouter,
} from "@tanstack/react-router";
import { useState } from "react";
import { ApiError } from "../client/api.ts";
import { SignedOut, SignInError } from "../client/signin.ts";
import { Button } from "../ui/Button.tsx";
import { looks } from "../ui/looks.ts";
import { said } from "../ui/said.ts";
import { Wordmark } from "../ui/Logo.tsx";
import { Mark } from "../ui/Mark.tsx";
import { Notice } from "./Notice.tsx";
import notice from "./Notice.module.css";
import { SignInPage } from "./SignInPage.tsx";
import { NewSpace } from "../surfaces/space/NewSpace.tsx";
import {
  OpenSpace,
  useMakesSpaces,
  useMe,
  useSpace,
  useSpaces,
} from "./queries.ts";
import frame from "./Window.module.css";

// What the window says where an address has nothing to show.

// What a sheet says while the window waits for what it is about to show:
// the name of what it waits for.
export function Waiting({ title = "Loading" }: { title?: string }) {
  return (
    <Notice>
      <p className={notice.waiting} role="status">
        <Mark busy size={18} />
        {title}
      </p>
    </Notice>
  );
}

// The window waits before it opens. Its mark is where the page has it until
// the app draws.
function Opening({ title }: { title: string }) {
  return (
    <div className={notice.opening}>
      <img src="/favicon.svg" width={60} height={60} alt="" />
      <p role="status">{title}</p>
    </div>
  );
}

// The window waits for the server, before it knows whom it opens for.
export function Connecting() {
  return <Opening title="Connecting to the server" />;
}

// The window waits for the server to take the sign-in of the person whom
// the identity provider sent back.
export function SigningIn() {
  return <Opening title="Signing in" />;
}

// What could not be read, why, and a way to read it again.
export function Failure({ title, error }: { title: string; error: unknown }) {
  const router = useRouter();
  return (
    <Notice title={title}>
      <p>{said(error)}</p>
      <Button onClick={() => router.invalidate()}>Try again</Button>
    </Notice>
  );
}

// The window did not open: whoever opens it has not signed in, or could not, or the
// server was not reached. After a sign-in they go on where they are, or to the
// address to.
export function NotOpened({
  error,
  to,
}: Pick<ErrorComponentProps, "error"> & { to?: "/" }) {
  if (error instanceof SignedOut) return <SignInPage to="/" again />;
  if (error instanceof SignInError) return <SignInPage why={error} to={to} />;
  // The server takes no requests without a credential, and names no provider.
  if (error instanceof ApiError && error.status === 401) return <SignInPage />;
  return (
    <div className={frame.window}>
      <span className={notice.name}>
        <Wordmark height={30} />
      </span>
      <Failure title="Could not reach the server" error={error} />
    </div>
  );
}

// The window goes on by itself once it learns of a space, unless the person makes
// it here: then it goes where that leads.
export function NoSpaces() {
  const [first] = useSpaces();
  const makes = useMakesSpaces();
  const { admin } = useMe();
  const [making, setMaking] = useState(false);
  if (first && !making) {
    return (
      <Navigate to="/s/$space" params={{ space: first.name }} replace={true} />
    );
  }
  return (
    <Notice title="No spaces" empty>
      {makes ? (
        <>
          <p>Agents live in spaces. Create the first one.</p>
          <Button tone="primary" onClick={() => setMaking(true)}>
            New space
          </Button>
          <NewSpace open={making} onClose={setMaking} />
        </>
      ) : admin ? (
        <p>Declare the first one with a Space resource.</p>
      ) : (
        <p>You have no role in a space on this server.</p>
      )}
    </Notice>
  );
}

// The pages of the space of the address, for as long as the person sees the space:
// it can be deleted while it is open, or they can lose their role in it. The pages
// have the space from here, so that none is drawn without it before they go.
export function InSpace() {
  const space = useSpace();
  if (!space) return <NoSuchSpace />;
  return (
    <OpenSpace value={space}>
      <Outlet />
    </OpenSpace>
  );
}

export function NoSuchSpace() {
  return (
    <Notice title="No such space" empty>
      <p>It does not exist, or you have no role in it.</p>
      <Link to="/" {...looks()}>
        Go to your space
      </Link>
    </Notice>
  );
}

export function NoSuchPage() {
  return (
    <Notice title="Page not found" empty>
      <p>Nothing is at this address.</p>
      <Link to="/" {...looks()}>
        Go to your space
      </Link>
    </Notice>
  );
}
