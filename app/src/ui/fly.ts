import { flushSync } from "react-dom";

// Lets what the page shows change its place in one move, where the browser
// can and the person does not mind.
export function fly(change: () => void) {
  if (
    !document.startViewTransition ||
    matchMedia("(prefers-reduced-motion: reduce)").matches
  )
    return change();
  // A move that another cuts short, or that nobody sees, is no failure: the
  // page changes all the same.
  document.startViewTransition(() => flushSync(change)).ready.catch(() => {});
}
