import type { Platform, Store } from "./platform.ts";

// The app in a browser.

// A storage of the browser for the app's address. Where the browser gives
// none, nothing is kept.
function store(storage: () => Storage): Store {
  return {
    read(name) {
      try {
        return storage().getItem(name);
      } catch {
        return null;
      }
    },
    write(name, text) {
      try {
        if (text === null) storage().removeItem(name);
        else storage().setItem(name, text);
      } catch {
        // Not kept.
      }
    },
  };
}

export const web: Platform = {
  get server() {
    return location.origin;
  },
  fetch: (input, init) => fetch(input, init),
  socket: (address, protocols) => new WebSocket(address, protocols),
  settings: store(() => localStorage),
  secrets: store(() => sessionStorage),
  drafts: store(() => sessionStorage),
  // What serves the app may name the client and its scopes in config.json,
  // beside the app. An empty text names none.
  async client() {
    const named: { client_id?: string; scopes?: string } = {};
    try {
      const response = await fetch("/config.json");
      const config: unknown = response.ok ? await response.json() : null;
      for (const setting of ["client_id", "scopes"] as const) {
        const value = (config as Record<string, unknown> | null)?.[setting];
        if (typeof value === "string" && value !== "") named[setting] = value;
      }
    } catch {
      // No such file, or not JSON.
    }
    return named;
  },
  get redirectUri() {
    return new URL("/callback", location.origin).href;
  },
  leave(url) {
    location.assign(url);
  },
};
