/// <reference types="vitest/config" />
import { readFileSync } from "node:fs";
import react from "@vitejs/plugin-react";
import {
  type Connect,
  defineConfig,
  loadEnv,
  type Plugin,
  type ProxyOptions,
} from "vite";
import { viteStaticCopy } from "vite-plugin-static-copy";

// AVIARY_API is what the development server passes /v1 and /a2a on to: an API,
// for which the app asks for a key, or an installed app such as
// http://localhost:8082, whose server adds one. Without it, the development
// server serves the app on the example installation in the browser.
//
// AVIARY_CLIENT_ID is the client of the identity provider with which people
// sign in to the app, if it is not the one that the API names for
// command-line tools, and AVIARY_SCOPES are the scopes that the app then asks
// for, separated by spaces, if not that client's without offline_access.
export default defineConfig(({ command, mode }) => {
  const env = loadEnv(mode, process.cwd(), "AVIARY_");
  const api = env.AVIARY_API;
  // Tests use the example installation too. A build never does.
  const example = mode === "test" || (command === "serve" && !api);
  const passOn: ProxyOptions = {
    target: api,
    changeOrigin: true,
    // A terminal is a WebSocket, which the API takes only from a page of
    // its own address. A page that this server serves is one for it, as
    // this server stands for the API there.
    ws: true,
    configure: (proxy) =>
      proxy.on("proxyReqWs", (passed, request) => {
        const { origin, host } = request.headers;
        if (origin && URL.canParse(origin) && new URL(origin).host === host) {
          passed.setHeader("origin", new URL(api!).origin);
        }
      }),
  };
  return {
    plugins: [
      react(),
      config({ client_id: env.AVIARY_CLIENT_ID, scopes: env.AVIARY_SCOPES }),
      pdfData(),
      licenses(),
    ],
    define: { __EXAMPLE__: JSON.stringify(example) },
    build: {
      // Most licenses of the bundled packages, the typefaces included, must
      // accompany every copy.
      license: { fileName: "licenses.md" },
      // The libraries are apart from the app, which changes more often: a
      // browser keeps them from one release of the app to the next. What
      // the app reads only when it is needed stays apart from both.
      rolldownOptions: {
        output: {
          codeSplitting: {
            groups: [
              {
                // What reads the parts that are read when they are
                // needed. Left to itself it is with the first such part
                // that reads parts of its own, as the editor does its
                // languages, and the app would read that part as it
                // starts.
                name: "parts",
                test: /vite\/preload-helper/,
              },
              {
                name: "react",
                test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/,
              },
              {
                name: "a2a",
                test: /node_modules[\\/](@a2a-js|jose)[\\/]/,
              },
              {
                name: "panels",
                test: /node_modules[\\/]react-resizable-panels[\\/]/,
              },
              {
                name: "markdown",
                test: /node_modules[\\/](react-markdown|remark-[^\\/]+|rehype-[^\\/]+|micromark[^\\/]*|mdast-[^\\/]+|hast-[^\\/]+|unist-[^\\/]+|unified|vfile[^\\/]*|lowlight|highlight\.js)[\\/]/,
              },
              {
                name: "pdf",
                test: /node_modules[\\/]pdfjs-dist[\\/]/,
              },
              {
                name: "terminal",
                test: /node_modules[\\/]@xterm[\\/]/,
              },
              {
                // The editor without its languages, each of which is
                // read when a file in it opens.
                name: "editor",
                test: /node_modules[\\/](@codemirror[\\/](state|view|commands|language|language-data|search|autocomplete|lint)|@lezer[\\/](common|highlight|lr)|@marijn|style-mod|w3c-keyname|crelt)[\\/]/,
              },
              {
                // A2UI, which the app reads with the first surface that an
                // agent draws.
                name: "a2ui",
                test: /node_modules[\\/](@a2ui|@lit|lit|lit-html|lit-element|@preact[\\/]signals-core|zod|zod-to-json-schema|validate-color|markdown-it|linkify-it|mdurl|uc\.micro|punycode\.js|clsx)[\\/]/,
              },
              {
                name: "libraries",
                test: /node_modules[\\/](?!(oauth4webapi|@codemirror|@lezer)[\\/])/,
              },
            ],
          },
        },
      },
    },
    server: {
      proxy: api ? { "/v1": passOn, "/a2a": passOn } : undefined,
      // A test compares the app's catalog with the one that agents are told
      // of, which is outside the app.
      fs: mode === "test" ? { allow: [".", "../runner/a2ui"] } : undefined,
    },
    test: {
      environment: "happy-dom",
      setupFiles: ["src/test.setup.ts"],
      // Some tests walk through a whole screen, which takes up to ten seconds on
      // GitHub's machines while the other files run beside them, and more when
      // those are slow.
      testTimeout: 180_000,
      hookTimeout: 180_000,
    },
  };
});

// Checks that every package in licenses.md is under a license that is allowed,
// as images/licenses/gather.sh does for the images, and has its text. It adds
// that of a package that keeps it elsewhere than Vite looks for it.
function licenses(): Plugin {
  const allowed = ["Apache-2.0", "BSD-3-Clause", "ISC", "MIT", "OFL-1.1"];
  const elsewhere: Record<string, string> = {
    pretendard: "dist/LICENSE.txt",
  };
  return {
    name: "aviary-licenses",
    apply: "build",
    generateBundle: {
      order: "post",
      handler(_options, bundle) {
        const file = bundle["licenses.md"];
        if (file?.type !== "asset") this.error("There is no licenses.md.");
        const [head, ...packages] = String(file.source).split(/^(?=## )/m);
        if (!packages.length) this.error("licenses.md has no packages.");
        file.source = [
          head,
          ...packages.map((section) => {
            const [title, ...text] = section.trim().split("\n");
            const [, name, license] = /^## (\S+) - \S+ \((.*)\)$/.exec(title)!;
            if (!allowed.includes(license)) {
              this.error(`${name} is under ${license}, which is not allowed.`);
            }
            if (text.join("").trim()) return section;
            const at = elsewhere[name];
            if (!at) this.error(`${name} comes without its license.`);
            const own = readFileSync(`node_modules/${name}/${at}`, "utf8");
            return `${title}\n\n${own.trim()}\n\n`;
          }),
        ].join("");
      },
    },
  };
}

// Serves what PDF.js reads as it needs it at /pdfjs, with its licenses:
// the typefaces and character maps that a PDF may leave out, and the
// decoders of pictures that browsers lack. PDF.js takes the typefaces from
// the system, except those of symbols. Where the system has nothing like
// Helvetica, it would take Liberation Sans from here, whose license is the
// GPL. Without it, the browser's own sans-serif is used.
function pdfData() {
  const from = "node_modules/pdfjs-dist/";
  const data = [
    "cmaps/*",
    "standard_fonts/FoxitDingbats.pfb",
    "standard_fonts/FoxitSymbol.pfb",
    "standard_fonts/LICENSE_FOXIT",
    "wasm/*{_nowasm_fallback.js,JBIG2,OPENJPEG}",
  ];
  return viteStaticCopy({
    targets: data.map((files) => ({
      src: from + files,
      dest: "pdfjs",
      rename: { stripBase: 2 },
    })),
  });
}

// Serves config.json, in which what serves the app names the client and its
// scopes.
function config(named: Record<string, string | undefined>): Plugin {
  const serve: Connect.NextHandleFunction = (_request, response) => {
    response.setHeader("content-type", "application/json");
    response.end(JSON.stringify(named));
  };
  return {
    name: "aviary-config",
    configureServer: (server) =>
      void server.middlewares.use("/config.json", serve),
    configurePreviewServer: (server) =>
      void server.middlewares.use("/config.json", serve),
  };
}
