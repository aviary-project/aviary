import type { ReactNode } from "react";
import type { Agent, Sandbox } from "../../client/api.ts";
import type { Lives } from "../../ui/Roost.tsx";
import { Declared } from "../space/Declared.tsx";
import card from "./AgentCard.module.css";
import styles from "./SandboxCard.module.css";
import { SandboxScene } from "./SandboxScene.tsx";
import { imageNameOf, sizeOf } from "./sandboxes.ts";

// A sandbox as a card: the home of the birds of the agents that run in it, and under that
// its name, how large it is, and at the foot its image and how many agents use it.
export function SandboxCard({
  sandbox: { name, builtin, declared, image, resources },
  title,
  agents,
  stateOf,
}: {
  sandbox: Sandbox;
  // What leads to the sandbox by its name.
  title: ReactNode;
  agents: Agent[];
  stateOf: (agent: Agent) => Lives["state"];
}) {
  return (
    <div className={`${card.card} ${styles.card}`}>
      <SandboxScene
        name={name}
        limits={resources.limits}
        birds={agents.map((agent) => ({
          name: agent.name,
          state: stateOf(agent),
        }))}
        size={100}
        className={styles.scene}
      />
      <div className={card.text}>
        <div className={card.identity}>
          <h3>{title}</h3>
          {declared && <Declared kind="sandboxes" />}
        </div>
        <p>{sizeOf(resources.limits)}</p>
        <footer>
          {builtin ? <span>Built-in</span> : <code>{imageNameOf(image)}</code>}
          <span>
            {agents.length === 0
              ? "No agents"
              : agents.length === 1
                ? "1 agent"
                : `${agents.length} agents`}
          </span>
        </footer>
      </div>
    </div>
  );
}
