import { AlertDialog } from "@base-ui/react/alert-dialog";
import { type ReactNode, useState } from "react";
import { Button } from "./Button.tsx";
import styles from "./Confirm.module.css";
import type { Tone } from "./looks.ts";

// Asks whether the person means what cannot be taken back: title asks,
// children say what goes with it, if the title does not, and action names the button
// that does it. It
// closes once that is done, and says why if it was not, after failed. field is
// what the person fills in first, until which it is not ready, and tone that of
// the button where it does nothing dangerous.
export function Confirm({
  open,
  onClose,
  title,
  action,
  failed,
  onConfirm,
  field,
  ready = true,
  tone = "danger",
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  action: string;
  failed: string;
  onConfirm: () => Promise<unknown>;
  field?: ReactNode;
  ready?: boolean;
  tone?: Tone;
  children?: ReactNode;
}) {
  const [doing, setDoing] = useState(false);
  const [refused, setRefused] = useState<string>();
  const confirm = async () => {
    setDoing(true);
    setRefused(undefined);
    try {
      await onConfirm();
      onClose();
    } catch (error) {
      setRefused(error instanceof Error ? error.message : String(error));
    } finally {
      setDoing(false);
    }
  };
  return (
    <AlertDialog.Root
      open={open}
      onOpenChange={(next) => {
        if (next) return;
        setRefused(undefined);
        onClose();
      }}
    >
      <AlertDialog.Portal>
        <AlertDialog.Backdrop className={styles.backdrop} />
        <AlertDialog.Popup className={styles.dialog}>
          <AlertDialog.Title className={styles.title}>
            {title}
          </AlertDialog.Title>
          {children && (
            <AlertDialog.Description className={styles.says}>
              {children}
            </AlertDialog.Description>
          )}
          <form
            onSubmit={(event) => {
              event.preventDefault();
              if (ready && !doing) void confirm();
            }}
          >
            {field && <div className={styles.field}>{field}</div>}
            {refused && (
              <p className={styles.refused} role="alert">
                {failed}: {refused}
              </p>
            )}
            <div className={styles.actions}>
              <AlertDialog.Close render={<Button />}>Cancel</AlertDialog.Close>
              <Button tone={tone} type="submit" disabled={doing || !ready}>
                {action}
              </Button>
            </div>
          </form>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
