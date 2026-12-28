import { Combobox } from "@base-ui/react/combobox";
import { Dialog } from "@base-ui/react/dialog";
import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Link2, X } from "lucide-react";
import { type RefObject, useRef, useState } from "react";
import {
  ApiError,
  type Candidate,
  type Member,
  memberName,
  type Role,
  roles,
} from "../../client/api.ts";
import { useApi } from "../../shell/queries.ts";
import { means, roleName } from "../../shell/roles.ts";
import { Button } from "../../ui/Button.tsx";
import { useCopy } from "../../ui/copy.ts";
import { Icon } from "../../ui/Icon.tsx";
import menu from "../../ui/menu.module.css";
import { said } from "../../ui/said.ts";
import { useSettled } from "../../ui/settled.ts";
import table from "../../ui/Table.module.css";
import { useWritten } from "../../ui/written.ts";
import styles from "./AddMembers.module.css";
import { Face } from "./Face.tsx";
import { called, signedIn } from "./members.ts";
import { candidatesQuery } from "./queries.ts";

// Adds people and groups to the space, several at once with one role. members has it
// already. One that no one owns needs an owner first.
export function AddMembers({
  space,
  members,
  open,
  onClose,
}: {
  space: string;
  members: Member[];
  open: boolean;
  onClose: () => void;
}) {
  const field = useRef<HTMLInputElement>(null);
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => !next && onClose()}
      disablePointerDismissal
    >
      <Dialog.Portal>
        <Dialog.Backdrop className={styles.backdrop} />
        <Dialog.Popup className={styles.dialog} initialFocus={field}>
          <Dialog.Title className={styles.title}>
            Add members to {space}
          </Dialog.Title>
          <Adding
            space={space}
            members={members}
            field={field}
            onClose={onClose}
          />
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function Adding({
  space,
  members,
  field,
  onClose,
}: {
  space: string;
  members: Member[];
  field: RefObject<HTMLInputElement | null>;
  onClose: () => void;
}) {
  const api = useApi();
  const queryClient = useQueryClient();
  const [picked, setPicked] = useState<Candidate[]>([]);
  const { written, write, root, input } = useWritten();
  const [role, setRole] = useState<Role>(
    members.some((one) => one.role === "owner") ? "user" : "owner",
  );
  const [adding, setAdding] = useState(false);
  const [refused, setRefused] = useState<string>();
  const [copied, copy] = useCopy();

  const sought = written.trim();
  const settled = useSettled(sought, 180);
  const found = useQuery({
    ...candidatesQuery(api, space, settled),
    enabled: settled === sought,
  });
  // What was found for another text is not there to be picked.
  const searching = settled !== sought || found.isPending;
  const offered = searching
    ? []
    : [...(found.data ?? []), ...byItsName(sought, found.data)].filter(
        (one) => !picked.some((other) => memberName(other) === memberName(one)),
      );

  const add = async () => {
    setAdding(true);
    setRefused(undefined);
    const kept = api.members(space);
    const left: Candidate[] = [];
    let why = "";
    for (const one of picked) {
      try {
        await kept.register({ user: one.user, group: one.group, role });
      } catch (error) {
        left.push(one);
        why ||= `Could not add ${called(one)}: ${
          error instanceof ApiError && error.code === "exists"
            ? "the space has this member already"
            : said(error)
        }`;
      }
    }
    await queryClient.invalidateQueries({ queryKey: ["members", space] });
    setAdding(false);
    if (left.length === 0) return onClose();
    setPicked(left);
    setRefused(why);
  };
  return (
    <>
      <Combobox.Root
        multiple
        autoHighlight
        items={offered}
        filter={null}
        value={picked}
        onValueChange={(next: Candidate[]) => {
          setPicked(next);
          write("");
          setRefused(undefined);
        }}
        {...root}
        itemToStringLabel={called}
        itemToStringValue={memberName}
        isItemEqualToValue={(one: Candidate, other: Candidate) =>
          memberName(one) === memberName(other)
        }
      >
        <Combobox.InputGroup className={styles.field}>
          <Combobox.Chips className={styles.chips}>
            {picked.map((one) => (
              <Combobox.Chip
                key={memberName(one)}
                className={styles.chip}
                aria-label={called(one)}
              >
                <Face who={one} />
                <span>{called(one)}</span>
                <Combobox.ChipRemove aria-label={`Do not add ${called(one)}`}>
                  <Icon glyph={X} size={13} />
                </Combobox.ChipRemove>
              </Combobox.Chip>
            ))}
            <Combobox.Input
              {...input}
              ref={field}
              aria-label="Find people and groups"
              placeholder={
                picked.length === 0 ? "Name, user name or group" : undefined
              }
            />
          </Combobox.Chips>
        </Combobox.InputGroup>
        <Combobox.Portal>
          <Combobox.Positioner
            className={styles.over}
            align="start"
            sideOffset={6}
          >
            <Combobox.Popup
              className={`${menu.popup} ${styles.popup}`}
              aria-busy={searching}
            >
              <Combobox.Status className={styles.status}>
                {searching
                  ? "Searching"
                  : found.isError
                    ? `Could not search: ${said(found.error)}`
                    : offered.length === 0 && "No one else found"}
              </Combobox.Status>
              <Combobox.List className={styles.list}>
                {(one: Candidate) => {
                  const had = members.find(
                    (other) => memberName(other) === memberName(one),
                  );
                  return (
                    <Combobox.Item
                      key={memberName(one)}
                      value={one}
                      disabled={!!had}
                      className={styles.item}
                    >
                      <Face large who={one} />
                      <span className={table.lines}>
                        <span>{offeredAs(one)}</span>
                        <small>{aboutOf(one, had)}</small>
                      </span>
                      {had ? (
                        <em>{roleName(had.role)} already</em>
                      ) : (
                        one.role && (
                          <em>
                            {roleName(one.role)} by {groupOf(one.by!)}
                          </em>
                        )
                      )}
                    </Combobox.Item>
                  );
                }}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>
      <div>
        <RadioGroup
          className={styles.roles}
          aria-label="Role"
          value={role}
          onValueChange={(chosen) => setRole(chosen as Role)}
        >
          {roles.map((one) => (
            <Radio.Root key={one} value={one} className={styles.role}>
              <i aria-hidden />
              <b>{roleName(one)}</b>
              <small>{means[one]}</small>
            </Radio.Root>
          ))}
        </RadioGroup>
        <p className={styles.reads}>
          With any role they read the sessions of everyone in the space.
        </p>
      </div>
      {refused && (
        <p className={styles.refused} role="alert">
          {refused}
        </p>
      )}
      <div className={styles.foot}>
        <button
          type="button"
          onClick={() =>
            copy(`${window.location.origin}/s/${encodeURIComponent(space)}`)
          }
        >
          <Icon glyph={copied ? Check : Link2} size={15} />
          {copied ? "Copied" : `Copy link to ${space}`}
        </button>
        <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
        <Button
          tone="primary"
          disabled={adding || picked.length === 0}
          onClick={() => void add()}
        >
          {picked.length > 1
            ? `Add ${picked.length} as ${roleName(role)}s`
            : `Add as ${roleName(role)}`}
        </Button>
      </div>
    </>
  );
}

// The user and the group of the name that the person wrote, unless they were found.
// What has a space in it is the name of a person, and no user name.
function byItsName(name: string, found: Candidate[] = []): Candidate[] {
  const user = name.toLowerCase();
  const offered: Candidate[] = [];
  if (user && !/\s/.test(user) && !found.some((one) => one.user === user))
    offered.push({ user });
  if (name && !found.some((one) => one.group === name))
    offered.push({ group: name });
  return offered;
}

// Whether someone has signed in as the user or of the group.
const known = ({ person, people }: Candidate) =>
  person !== undefined || people !== undefined;

const offeredAs = (one: Candidate) =>
  known(one) ? called(one) : `${one.group ? "Group" : "User"} “${called(one)}”`;

function aboutOf(one: Candidate, had?: Member): string {
  if (one.group)
    return known(one)
      ? `Group · ${signedIn(one.people!)}`
      : "For when one of its people signs in";
  // The provider has given the user name to someone else since.
  if (had?.person && one.person && had.person.id !== one.person.id)
    return `Here ${one.user} is still ${had.person.name}: remove them first`;
  return known(one) ? one.user! : "For when they first sign in";
}

// The group of the name of a member.
const groupOf = (name: string) => name.slice(name.indexOf("/") + 1);
