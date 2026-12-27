import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import type { ReactNode } from "react";
import styles from "./Appearance.module.css";
import { layouts, type Settings, useSettings } from "../../shell/settings.ts";
import { Bird } from "../../ui/Bird.tsx";
import { Mark } from "../../ui/Mark.tsx";
import { Dot } from "../../ui/Dot.tsx";
import { Segmented } from "../../ui/Segmented.tsx";
import { Group, Row } from "../../shell/Page.tsx";
import { SettingsPage } from "./SettingsPage.tsx";

const themes = [
  { value: "system", name: "System" },
  { value: "light", name: "Light" },
  { value: "dark", name: "Dark" },
] as const;

const airs = [
  { value: "paper", name: "Paper" },
  { value: "linen", name: "Linen" },
  { value: "night", name: "Night" },
  { value: "sky", name: "Sky" },
] as const;

const sizes = [
  { value: "small", name: "Small" },
  { value: "medium", name: "Medium" },
  { value: "large", name: "Large" },
] as const;

const fonts = [
  { value: "pretendard", name: "Pretendard" },
  { value: "system", name: "System" },
] as const;

// How the app looks on this device.
export function Appearance() {
  const [settings, change] = useSettings();
  const { theme, air } = settings;
  return (
    <SettingsPage name="Appearance">
      <div className={styles.appearance}>
        <div className={styles.controls}>
          <Group title="Theme">
            <Looks
              label="Theme"
              value={theme}
              choices={themes}
              onChange={(theme) => change({ theme })}
              preview={(of) => (
                <>
                  {of !== "dark" && <Preview theme="light" air={air} />}
                  {of !== "light" && <Preview theme="dark" air={air} />}
                </>
              )}
            />
          </Group>
          <Group title="Backdrop">
            <Looks
              label="Backdrop"
              value={air}
              choices={airs}
              onChange={(air) => change({ air })}
              preview={(of) => <Preview theme={theme} air={of} />}
            />
          </Group>
          <Group title="Text and layout">
            <Row name="Contrast">
              <Segmented
                label="Contrast"
                value={settings.contrast}
                choices={[
                  { value: "standard", name: "Standard" },
                  { value: "higher", name: "Higher" },
                ]}
                onChange={(contrast) => change({ contrast })}
              />
            </Row>
            <Row name="Size">
              <Segmented
                label="Text size"
                value={settings.size}
                choices={sizes}
                onChange={(size) => change({ size })}
              />
            </Row>
            <Row name="Font">
              <Segmented
                label="Font"
                value={settings.font}
                choices={fonts}
                onChange={(font) => change({ font })}
              />
            </Row>
            <Row name="Messages">
              <Segmented
                label="Message width"
                value={settings.width}
                choices={[
                  { value: "column", name: "Column" },
                  { value: "full", name: "Full width" },
                ]}
                onChange={(width) => change({ width })}
              />
            </Row>
            <Row name="Session list">
              <Segmented
                label="Session list layout"
                value={settings.density}
                choices={layouts}
                onChange={(density) => change({ density })}
              />
            </Row>
          </Group>
        </div>
        <Sample settings={settings} />
      </div>
    </SettingsPage>
  );
}

// Show the chosen type at reading size, with example content only.
function Sample({ settings }: { settings: Settings }) {
  return (
    <section className={styles.sample} aria-label="Preview">
      <h2>Preview</h2>
      <div className={styles.window} aria-hidden>
        <div className={styles.sessions}>
          <b>Today</b>
          {[
            ["reviewer", "Review changes", "10:42"],
            ["docs-writer", "Release notes", "09:16"],
            ["qa-runner", "Run tests", "08:55"],
          ].map(([name, title, time]) => (
            <div key={name}>
              <Mark name={name} />
              <span>{title}</span>
              {settings.density === "detailed" && (
                <small>
                  {name} · {time}
                </small>
              )}
            </div>
          ))}
        </div>
        <div className={styles.chat}>
          <div className={styles.head}>
            <Bird name="reviewer" size={44} />
            <b>
              Review changes<small>reviewer</small>
            </b>
          </div>
          <div className={styles.messages} data-width={settings.width}>
            <p>Is the fix ready to merge?</p>
            <small>Read 2 files · 4s</small>
            <p>
              The retry logic looks good. I’d add one test for a timeout before
              merging.
            </p>
            <code>retry.test.ts</code>
            <span>
              <Dot state="waiting" silent /> Needs you
            </span>
          </div>
        </div>
      </div>
      <p>Changes are saved on this device.</p>
    </section>
  );
}

// Choices of how the app looks, each shown.
function Looks<Value extends string>({
  label,
  value,
  choices,
  onChange,
  preview,
}: {
  label: string;
  value: Value;
  choices: readonly { value: Value; name: string }[];
  onChange: (value: Value) => void;
  preview: (value: Value) => ReactNode;
}) {
  return (
    <RadioGroup
      className={styles.looks}
      data-backdrops={label === "Backdrop" || undefined}
      aria-label={label}
      value={value}
      onValueChange={onChange}
    >
      {choices.map(({ value, name }) => (
        <Radio.Root key={value} value={value} className={styles.look}>
          <span className={styles.preview} aria-hidden>
            {preview(value)}
          </span>
          {name}
        </Radio.Root>
      ))}
    </RadioGroup>
  );
}

// The window of the app, in small: its rail, its sessions, and beside them a
// conversation on a sheet.
function Preview({ theme, air }: Pick<Settings, "theme" | "air">) {
  return (
    <span className={styles.mock} data-theme={theme} data-air={air}>
      <span data-theme={air === "night" ? "dark" : theme}>
        <b />
        <i />
        <i />
        <i />
      </span>
      <span>
        <b />
        <i />
        <i />
        <i />
        <i />
      </span>
      <span>
        <i />
        <i />
        <i />
        <b />
      </span>
    </span>
  );
}
