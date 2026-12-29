import { linkOptions, useRouter, useRouterState } from "@tanstack/react-router";
import { X } from "lucide-react";
import type { ReactNode } from "react";
import { among } from "../../shell/among.ts";
import { Page } from "../../shell/Page.tsx";
import { useMe, useSignIn } from "../../shell/queries.ts";
import { hasAccount, makesTokens } from "../../shell/roles.ts";
import { Tabs } from "../../shell/Tabs.tsx";
import { IconButton } from "../../ui/IconButton.tsx";

const appearance = {
  name: "Appearance",
  to: linkOptions({ to: "/settings/appearance", ...among }),
};
const account = {
  name: "Account",
  to: linkOptions({ to: "/settings/account", ...among }),
};
const tokens = {
  name: "Access tokens",
  to: linkOptions({ to: "/settings/tokens", ...among }),
};

// A kind of the settings of the app, beside the others. What closes the settings
// goes back to where the person was, if they came from the app, or else to the
// app's address.
export function SettingsPage({
  name,
  tools,
  whole,
  children,
}: {
  name: string;
  tools?: ReactNode;
  // Whether it has all of the page, as a table does, and not a column of it.
  whole?: boolean;
  children: ReactNode;
}) {
  const me = useMe();
  const signIn = useSignIn();
  const router = useRouter();
  const fromApp = useRouterState({
    select: (state) => state.location.state.fromApp,
  });
  return (
    <Page
      wide={name === "Appearance"}
      whole={whole}
      label={name}
      title="Settings"
      tools={
        <>
          {tools}
          <IconButton
            label="Back to the app"
            glyph={X}
            onClick={() =>
              fromApp ? router.history.back() : router.navigate({ to: "/" })
            }
          />
        </>
      }
      tabs={
        <Tabs
          label="Settings"
          tabs={[
            appearance,
            ...(hasAccount(me, signIn) ? [account] : []),
            ...(makesTokens(me) ? [tokens] : []),
          ]}
        />
      }
    >
      {children}
    </Page>
  );
}
