import { AlertDialog } from "@base-ui/react/alert-dialog";
import { useState } from "react";
import confirm from "../../ui/Confirm.module.css";
import { Button } from "../../ui/Button.tsx";
import { Field } from "../../ui/Field.tsx";
import { Secret } from "./Secret.tsx";

// Tells a secret that was just made, which nothing shows again, until the person is done.
export function MadeSecret({
  title,
  secret,
  onClose,
}: {
  title: string;
  secret?: string;
  onClose: () => void;
}) {
  // It stays as the dialog closes.
  const [text, setText] = useState(secret);
  if (secret && secret !== text) setText(secret);
  return (
    <AlertDialog.Root
      open={!!secret}
      onOpenChange={(open) => !open && onClose()}
    >
      <AlertDialog.Portal>
        <AlertDialog.Backdrop className={confirm.backdrop} />
        <AlertDialog.Popup className={confirm.dialog}>
          <AlertDialog.Title className={confirm.title}>
            {title}
          </AlertDialog.Title>
          <div className={confirm.field}>
            <Field name="Key" group note="Shown only now">
              {text && <Secret text={text} />}
            </Field>
          </div>
          <div className={confirm.actions}>
            <AlertDialog.Close render={<Button tone="primary" />}>
              Done
            </AlertDialog.Close>
          </div>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
