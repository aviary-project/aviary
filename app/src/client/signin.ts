import type * as OAuth from "oauth4webapi";
import type { Fetch, Platform, Socket } from "../platform/platform.ts";
import { Api, ApiError, type Auth } from "./api.ts";

// Signs whoever opens the app in to the server: with an OpenID Connect identity
// provider, by the authorization code flow with PKCE as a public client, or with a
// key. The server's GET /v1/auth tells the provider, if the installation has one.

// The person signed out, and did not sign in again.
export class SignedOut extends Error {
  constructor() {
    super("signed out");
    this.name = "SignedOut";
  }
}

// The server gave no answer: it is down, or the device is offline.
export class Unreached extends Error {
  constructor(cause: unknown) {
    super("The server did not answer. Check your connection.", { cause });
    this.name = "Unreached";
  }
}

// Signing in failed, with why.
export class SignInError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "SignInError";
  }
}

// What the identity provider gave for a sign-in.
interface Tokens {
  access: string;
  refresh?: string;
  // When the access token expires, in milliseconds since 1970, if the
  // provider told, and when two thirds of its time are over.
  expires?: number;
  due?: number;
  // Whether the server took the access token, or one before it.
  taken: boolean;
}

// A sign-in that the person has left for the provider's page to complete.
interface Begun {
  state: string;
  verifier: string;
  // The address in the app that the person was going to.
  back: string;
}

// The OpenID Connect library. The app reads it when a sign-in needs it, and
// does without it where there is no identity provider.
type Library = typeof OAuth;
const library = (): Promise<Library> => import("oauth4webapi");

// The provider, the app as its client, and what the app asks of it.
interface Provider {
  oauth: Library;
  server: OAuth.AuthorizationServer;
  client: OAuth.Client;
  scope: string;
  // How requests reach the provider: by the platform, and without TLS only
  // to a provider that the server itself reaches so.
  options: {
    [OAuth.customFetch]: Fetch;
    [OAuth.allowInsecureRequests]: boolean;
  };
}

// The provider with which the app signs people in: that of the client which the
// server names for command-line tools, or the first that it takes tokens of.
const issuerOf = ({ issuers, cli }: Auth) =>
  issuers.find(({ url }) => url === cli?.issuer) ?? issuers[0];

// The names under which the platform holds a sign-in.
const KEY = "aviary.key";
const TOKENS = "aviary.tokens";
const BEGUN = "aviary.signin";
const SIGNED_OUT = "aviary.signed-out";
const REFUSED = "aviary.refused";

export class SignIn {
  // What the installation calls the identity provider with which people sign in, once
  // the server told, if there is one.
  provider?: string;
  readonly #platform: Platform;
  readonly #lost: () => void;
  #asked?: Promise<Auth>;
  #found?: Promise<Provider>;
  #finishing?: Promise<string>;
  #renewing?: Promise<boolean>;
  // When the app asks next whether the person has work, and whether it does so
  // now.
  #attending?: ReturnType<typeof setTimeout>;
  #asking = false;

  // lost is called when the server refuses the key, or the person's token and it
  // cannot be renewed: no one is then signed in any more.
  constructor(platform: Platform, lost: () => void) {
    this.#platform = platform;
    this.#lost = lost;
    // A window that opens takes the key that the browser keeps, but one in which
    // someone signed in or out does not: it would go on as someone else.
    const { secrets, settings } = platform;
    if (![KEY, TOKENS, BEGUN, SIGNED_OUT].some((name) => secrets.read(name))) {
      secrets.write(KEY, settings.read(KEY));
    }
  }

  // Whether someone signed in here, with the identity provider or a key.
  get signedIn(): boolean {
    return this.#key() !== null || this.#tokens() !== null;
  }

  // Resolves once requests go to the server as whoever signed in. If no one did, the
  // person signs in at the identity provider, to come back to the address back in
  // the app: the app leaves for the provider's page, and this does not resolve.
  // Where there is no provider it resolves too, and the server tells whether it
  // takes requests as they come: the app's own server can add a key to them. After
  // someone signed out it rejects with SignedOut, and after the server refused what
  // they signed in with, with a SignInError, until they sign in again.
  async ready(back: string): Promise<void> {
    await this.auth();
    if (this.#key() !== null) return;
    // Of a provider that the installation had.
    if (!this.provider) this.#platform.secrets.write(TOKENS, null);
    const tokens = this.#tokens();
    if (tokens && !expired(tokens)) {
      // A window that was loaded again has the token from before.
      if (this.#attending === undefined) this.#attend();
      return;
    }
    if (tokens && (await this.#renew())) return;
    const secrets = this.#platform.secrets;
    const refused = secrets.read(REFUSED);
    if (refused) throw new SignInError(refused);
    if (secrets.read(SIGNED_OUT)) throw new SignedOut();
    if (this.provider) return this.begin(back);
  }

  // Signs in with the key, if the server takes it: for as long as the window, or
  // with stay for those too that the browser opens later.
  async withKey(key: string, stay: boolean): Promise<void> {
    const refused = new SignInError("The server does not take this key.");
    // What no header can carry is no key.
    if (!/^[\x21-\x7e]+$/.test(key)) throw refused;
    try {
      await new Api(this.#platform.server, (input, init) =>
        this.#send(input, init, key),
      ).me();
    } catch (error) {
      throw error instanceof ApiError && error.status === 401 ? refused : error;
    }
    const { secrets, settings } = this.#platform;
    for (const name of [TOKENS, REFUSED, SIGNED_OUT]) secrets.write(name, null);
    secrets.write(KEY, key);
    settings.write(KEY, stay ? key : null);
  }

  // Has the person sign in at the identity provider, again even if the
  // provider still knows them, to come back to the address back in the app.
  // The app leaves for the provider's page, so this does not resolve.
  async begin(back: string, again = false): Promise<never> {
    const { oauth, server, client, scope } = await this.#find();
    if (!server.authorization_endpoint) {
      throw new SignInError("The identity provider has no page to sign in at.");
    }
    const begun: Begun = {
      state: oauth.generateRandomState(),
      verifier: oauth.generateRandomCodeVerifier(),
      back,
    };
    const url = new URL(server.authorization_endpoint);
    url.searchParams.set("response_type", "code");
    url.searchParams.set("client_id", client.client_id);
    url.searchParams.set("redirect_uri", this.#platform.redirectUri);
    url.searchParams.set("scope", scope);
    url.searchParams.set("state", begun.state);
    url.searchParams.set("code_challenge_method", "S256");
    url.searchParams.set(
      "code_challenge",
      await oauth.calculatePKCECodeChallenge(begun.verifier),
    );
    if (again) url.searchParams.set("prompt", "login");
    const secrets = this.#platform.secrets;
    secrets.write(BEGUN, JSON.stringify(begun));
    secrets.write(REFUSED, null);
    secrets.write(SIGNED_OUT, null);
    this.#platform.leave(url);
    return new Promise<never>(() => {});
  }

  // Completes the sign-in with what the identity provider sent the person
  // back with, and resolves with the address in the app that they were
  // going to. Those who ask while it completes get the one answer: the
  // provider takes a code once.
  finish(returned: URLSearchParams): Promise<string> {
    return (this.#finishing ??= this.#finish(returned).finally(() => {
      this.#finishing = undefined;
    }));
  }

  async #finish(returned: URLSearchParams): Promise<string> {
    // Also what to sign in with after this fails depends on it.
    await this.auth();
    const secrets = this.#platform.secrets;
    const begun = parse<Begun>(secrets.read(BEGUN));
    if (typeof begun?.state !== "string") {
      throw new SignInError("No sign-in was begun in this window.");
    }
    secrets.write(BEGUN, null);
    const { oauth, server, client, options } = await this.#find();
    try {
      const response = await oauth.authorizationCodeGrantRequest(
        server,
        client,
        oauth.None(),
        oauth.validateAuthResponse(server, client, returned, begun.state),
        this.#platform.redirectUri,
        begun.verifier,
        options,
      );
      this.#keep(
        await oauth.processAuthorizationCodeResponse(server, client, response),
        { taken: false },
      );
    } catch (error) {
      throw refusal(oauth, error);
    }
    // Only to an address in the app.
    return /^\/(?!\/)/.test(begun.back) ? begun.back : "/";
  }

  // Forgets the sign-in, and the key that the browser keeps for its windows.
  signOut() {
    const { secrets, settings } = this.#platform;
    for (const name of [KEY, TOKENS, REFUSED]) secrets.write(name, null);
    settings.write(KEY, null);
    secrets.write(SIGNED_OUT, "1");
  }

  // Sends a request to the server as whoever signed in: with the key, or with the
  // person's token, which it renews when it expired or the server refuses it. If no
  // one is signed in it sends the request as it is.
  readonly fetch: Fetch = async (input, init) => {
    const { secrets, settings } = this.#platform;
    const key = this.#key();
    if (key !== null) {
      const response = await this.#send(input, init, key);
      if (response.status === 401 && this.#key() === key) {
        secrets.write(KEY, null);
        if (settings.read(KEY) === key) settings.write(KEY, null);
        secrets.write(REFUSED, "The server does not take your key any more.");
        this.#lost();
      }
      return response;
    }
    let tokens = await this.#fresh();
    if (!tokens) return this.#reach(input, init);
    let response = await this.#send(input, init, tokens.access);
    if (response.status === 401 && (await this.#renew())) {
      tokens = this.#tokens() ?? tokens;
      response = await this.#send(input, init, tokens.access);
    }
    if (response.status === 401) {
      // A token that the server never took would be refused again after
      // another sign-in: ready says so until the person signs in again.
      secrets.write(TOKENS, null);
      if (!tokens.taken) {
        secrets.write(
          REFUSED,
          "The server did not take the token of the identity provider.",
        );
      }
      this.#lost();
    } else if (!tokens.taken) {
      // Those of now: they can have been renewed meanwhile, or forgotten.
      const now = this.#tokens();
      if (now) {
        secrets.write(TOKENS, JSON.stringify({ ...now, taken: true }));
      }
    }
    // What a person does can begin work.
    if (init?.method && init.method !== "GET") this.#attend();
    return response;
  };

  // Opens a socket to the server as whoever signed in. A socket has no header
  // for the key or the token, which is so among the protocols that the socket
  // offers, as Kubernetes' clients offer theirs. If no one is signed in the socket
  // offers only the protocols.
  readonly socket = async (
    address: string,
    protocols: string[],
  ): Promise<Socket> => {
    const bearer = this.#key() ?? (await this.#fresh())?.access;
    return this.#platform.socket(
      address,
      bearer ? [...protocols, bearerProtocol + base64url(bearer)] : protocols,
    );
  };

  #send(
    input: RequestInfo | URL,
    init: RequestInit | undefined,
    bearer: string,
  ) {
    const headers = new Headers(init?.headers);
    headers.set("authorization", `Bearer ${bearer}`);
    return this.#reach(input, { ...init, headers });
  }

  // What fetch itself says of a server that it does not reach is for no
  // person, and is another thing in each browser.
  readonly #reach: Fetch = async (input, init) => {
    try {
      return await this.#platform.fetch(input, init);
    } catch (error) {
      throw error instanceof TypeError ? new Unreached(error) : error;
    }
  };

  // The person's tokens, renewed first if they have expired, or null if no
  // one is signed in.
  async #fresh(): Promise<Tokens | null> {
    const tokens = this.#tokens();
    if (!tokens || !expired(tokens)) return tokens;
    return (await this.#renew()) ? this.#tokens() : null;
  }

  // Work goes on as the person for as long as the server has a token of
  // theirs, but a window that no one sees sends no requests, and one that is
  // seen may send none for minutes. So once two thirds of the token's time are
  // over, the app asks the server whether the person has work, and renews the
  // token ahead only then: a provider can take that for a sign that the person
  // is there. A browser lets a window that no one sees act once a minute,
  // which is soon enough for a token that lasts five.
  #attend(ms?: number) {
    clearTimeout(this.#attending);
    const due = this.#tokens()?.due;
    if (due === undefined) return;
    this.#attending = setTimeout(
      () => void this.#renewForWork(),
      // The most that a timer takes. The app then asks too early.
      Math.min(Math.max(ms ?? due - Date.now(), 1000), 2 ** 31 - 1),
    );
  }

  async #renewForWork() {
    if (!this.#tokens()) return;
    const server = new Api(this.#platform.server, this.fetch);
    this.#asking = true;
    try {
      const { working } = await server.me();
      // It asks again once the person does something, or a request of theirs
      // renews the token.
      if (!working) return;
      if (Date.now() >= (this.#tokens()?.due ?? Infinity)) {
        if (!(await this.#renew())) return;
        // This brings the server the new one.
        await server.me();
      }
      this.#attend();
    } catch {
      this.#attend(30_000);
    } finally {
      this.#asking = false;
    }
  }

  #key(): string | null {
    return this.#platform.secrets.read(KEY);
  }

  #tokens(): Tokens | null {
    const tokens = parse<Tokens>(this.#platform.secrets.read(TOKENS));
    return typeof tokens?.access === "string" ? tokens : null;
  }

  #keep(
    granted: OAuth.TokenEndpointResponse,
    { taken, refresh }: { taken: boolean; refresh?: string },
  ) {
    const tokens: Tokens = {
      access: granted.access_token,
      refresh: granted.refresh_token ?? refresh,
      taken,
    };
    if (granted.expires_in !== undefined) {
      const lasts = granted.expires_in * 1000;
      tokens.expires = Date.now() + lasts;
      if (tokens.refresh) tokens.due = Date.now() + (lasts * 2) / 3;
    }
    this.#platform.secrets.write(TOKENS, JSON.stringify(tokens));
    // What is asked now tells whether to ask again.
    if (!this.#asking) this.#attend();
  }

  // How people sign in, as the server tells. A failure is asked again.
  auth(): Promise<Auth> {
    return (this.#asked ??= new Api(this.#platform.server, this.#reach)
      .auth()
      .then((auth) => {
        this.provider = issuerOf(auth)?.name;
        return auth;
      })
      .catch((error: unknown) => {
        this.#asked = undefined;
        throw error;
      }));
  }

  #find(): Promise<Provider> {
    return (this.#found ??= this.#discover().catch((error: unknown) => {
      this.#found = undefined;
      throw error;
    }));
  }

  // The app asks for the scopes of the client which the server names for
  // command-line tools, but not for a token that outlives the person's session
  // with the provider, unless the platform names it so.
  async #discover(): Promise<Provider> {
    const auth = await this.auth();
    const named = await this.#platform.client();
    const issuer = issuerOf(auth)?.url;
    const id = named.client_id ?? auth.cli?.client_id;
    if (!issuer || !id) {
      throw new SignInError("The server names no client to sign in with.");
    }
    const url = new URL(issuer);
    const oauth = await library();
    const options = {
      [oauth.customFetch]: this.#platform.fetch,
      [oauth.allowInsecureRequests]: url.protocol === "http:",
    };
    try {
      const response = await oauth.discoveryRequest(url, options);
      return {
        oauth,
        server: await oauth.processDiscoveryResponse(url, response),
        client: { client_id: id },
        scope:
          named.scopes ??
          (auth.cli?.scopes ?? ["openid"])
            .filter((scope) => scope !== "offline_access")
            .join(" "),
        options,
      };
    } catch (error) {
      throw refusal(oauth, error);
    }
  }

  // Renews the access token with the refresh token, and tells whether it
  // did. Requests that find the token expired at once renew it once.
  #renew(): Promise<boolean> {
    return (this.#renewing ??= this.#refresh().finally(() => {
      this.#renewing = undefined;
    }));
  }

  async #refresh(): Promise<boolean> {
    const tokens = this.#tokens();
    if (tokens?.refresh) {
      const { oauth, server, client, options } = await this.#find();
      try {
        const response = await oauth.refreshTokenGrantRequest(
          server,
          client,
          oauth.None(),
          tokens.refresh,
          options,
        );
        const granted = await oauth.processRefreshTokenResponse(
          server,
          client,
          response,
        );
        // The person can have signed out meanwhile.
        const now = this.#tokens();
        if (now?.access === tokens.access) this.#keep(granted, now);
        return this.#tokens() !== null;
      } catch (error) {
        // The provider not being reached, or being too busy, leaves the
        // sign-in as it is.
        if (
          !(error instanceof oauth.ResponseBodyError) ||
          error.status === 429
        ) {
          throw refusal(oauth, error);
        }
      }
    }
    // What is left of a token can still be used.
    if (!tokens || expired(tokens)) {
      this.#platform.secrets.write(TOKENS, null);
    }
    return false;
  }
}

// What begins the protocol that a socket offers to tell its token.
const bearerProtocol = "base64url.bearer.authorization.k8s.io.";

// The text in base64url, without padding.
function base64url(text: string): string {
  const bytes = new TextEncoder().encode(text);
  return btoa(String.fromCodePoint(...bytes))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "");
}

// A little before the token expires, for the time that a request takes.
function expired(tokens: Tokens): boolean {
  return tokens.expires !== undefined && Date.now() > tokens.expires - 30_000;
}

function parse<T>(text: string | null): T | null {
  if (text === null) return null;
  try {
    return JSON.parse(text) as T;
  } catch {
    return null;
  }
}

// Why the identity provider did not sign the person in, for them to read.
function refusal(oauth: Library, error: unknown): SignInError {
  if (error instanceof SignInError) return error;
  if (
    error instanceof oauth.AuthorizationResponseError ||
    error instanceof oauth.ResponseBodyError
  ) {
    const said = error.error_description ?? error.error;
    return new SignInError(`The identity provider refused: ${said}`);
  }
  const why = error instanceof Error ? error.message : String(error);
  return new SignInError(`The identity provider was not reached: ${why}`);
}
