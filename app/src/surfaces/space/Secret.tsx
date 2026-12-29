import { Check, Copy } from "lucide-react";
import { useCopy } from "../../ui/copy.ts";
import { Button } from "../../ui/Button.tsx";
import { Icon } from "../../ui/Icon.tsx";
import styles from "./Credentials.module.css";

// A key or a token that was just made, which nothing shows again.
export function Secret({ text }: { text: string }) {
  const [copied, copy] = useCopy();
  return (
    <div className={styles.secret}>
      <code>{text}</code>
      <Button small tone="primary" onClick={() => copy(text)}>
        <Icon glyph={copied ? Check : Copy} size={14} />
        {copied ? "Copied" : "Copy"}
      </Button>
    </div>
  );
}
