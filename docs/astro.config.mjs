import { defineConfig } from "astro/config";
import { satteri } from "@astrojs/markdown-satteri";
import starlight from "@astrojs/starlight";
import starlightImageZoom from "starlight-image-zoom";
import starlightLinksValidator from "starlight-links-validator";

// Pages link to each other by file path, so the links also work when the
// files are read in the repository. route turns such a link into the page's
// address: its file's path under this directory, without the extension.
const pages = new URL("./src/content/docs/", import.meta.url).href;

function route(url, fileURL) {
  const [path, anchor] = url.split("#");
  if (!fileURL || !/\.mdx?$/.test(path) || /^[a-z][a-z0-9+.-]*:/i.test(path))
    return url;
  const file = new URL(path, fileURL).href;
  if (!file.startsWith(pages)) return url;
  const page = file
    .slice(pages.length)
    .replace(/(^|\/)index\.mdx?$|\.mdx?$/, "$1");
  const slash = page && !page.endsWith("/") ? "/" : "";
  return `/${page}${slash}${anchor ? `#${anchor}` : ""}`;
}

const fileLinks = ({ fileURL }) => {
  const visit = (node, ctx) =>
    ctx.setProperty(node, "url", route(node.url, fileURL));
  return { name: "file-links", link: visit, definition: visit };
};

export default defineConfig({
  site: "https://aviary-project.dev",
  markdown: { processor: satteri({ mdastPlugins: [fileLinks] }) },
  integrations: [
    starlight({
      title: "Aviary",
      description:
        "Run AI agents in sandboxes on Kubernetes, and talk to them in a browser or from your own software.",
      logo: {
        light: "./src/assets/wordmark.svg",
        dark: "./src/assets/wordmark-dark.svg",
        replacesTitle: true,
      },
      favicon: "/favicon.svg",
      social: [
        {
          icon: "github",
          label: "GitHub",
          href: "https://github.com/aviary-project/aviary",
        },
      ],
      editLink: {
        baseUrl: "https://github.com/aviary-project/aviary/edit/main/docs/",
      },
      customCss: [
        "@fontsource-variable/plus-jakarta-sans",
        "@fontsource-variable/jetbrains-mono",
        "./src/styles/theme.css",
      ],
      components: { ThemeSelect: "./src/components/ThemeSelect.astro" },
      // Long commands stay on one line, so that they also work in PowerShell.
      expressiveCode: { defaultProps: { wrap: true } },
      // Fails the build on a link to a missing page or heading. Links to
      // localhost are allowed, since pages name the local cluster's addresses.
      // Images open full size when clicked.
      plugins: [
        starlightLinksValidator({ errorOnLocalLinks: false }),
        starlightImageZoom(),
      ],
      sidebar: [
        {
          label: "Start here",
          items: ["start/overview", "start/quick-start", "start/how-it-works"],
        },
        {
          label: "Use",
          items: [
            "use/conversations",
            "use/agents",
            "use/model-providers",
            "use/mcp-servers",
            "use/command-line",
          ],
        },
        {
          label: "Build on Aviary",
          items: ["build/call-an-agent", "build/applications"],
        },
        {
          label: "Operate",
          collapsed: true,
          items: [
            {
              label: "Plan",
              items: ["operate/architecture", "operate/security"],
            },
            {
              label: "Install",
              items: [
                "operate/installation",
                "operate/storage",
                "operate/sign-in",
                "operate/mirrors",
              ],
            },
            {
              label: "Configure",
              items: [
                "operate/spaces",
                "operate/gitops",
                "operate/secrets",
                "operate/egress",
                "operate/harness-images",
              ],
            },
            {
              label: "Run",
              items: [
                "operate/capacity",
                "operate/observability",
                "operate/backup",
                "operate/upgrades",
                "operate/troubleshooting",
                "operate/uninstall",
              ],
            },
          ],
        },
        {
          label: "Contribute",
          collapsed: true,
          items: [
            {
              label: "How to contribute",
              link: "https://github.com/aviary-project/aviary/blob/main/CONTRIBUTING.md",
            },
            "contribute/codebase",
            "contribute/development",
            "contribute/testing",
            "contribute/database-migrations",
            "contribute/releasing",
          ],
        },
        {
          label: "Reference",
          collapsed: true,
          items: [
            "reference/api/overview",
            {
              label: "Agents over A2A",
              items: [
                "reference/api/a2a",
                "reference/api/surfaces",
                "reference/extensions/activity/v1",
                "reference/extensions/edit/v1",
              ],
            },
            {
              label: "Management API",
              items: [
                "reference/api/sessions",
                "reference/api/turns",
                "reference/api/background-work",
                "reference/api/sandbox",
                "reference/api/events",
                "reference/api/registry",
                "reference/api/spaces",
                "reference/api/keys",
              ],
            },
            {
              label: "Operations",
              items: [
                "reference/configuration",
                "reference/resources",
                "reference/limits",
                "reference/cli",
                "reference/logs",
                "reference/metrics",
                "reference/harness",
              ],
            },
          ],
        },
      ],
    }),
  ],
});
