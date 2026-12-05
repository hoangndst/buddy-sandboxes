import Image from "next/image";
import { Cube } from "@phosphor-icons/react";

export const harnessNames: Record<string, string> = {
  codex: "Codex",
  claude: "Claude Code",
  "claude-code": "Claude Code",
  opencode: "OpenCode",
  hermes: "Hermes",
  shell: "Shell",
};

const logos: Record<string, string> = {
  codex: "/codex.svg",
  claude: "/claude.svg",
  "claude-code": "/claude.svg",
  opencode: "/opencode.svg",
  hermes: "/hermes.svg",
};

export function HarnessIcon({ id }: { id: string }) {
  const src = logos[id.toLowerCase()];
  return src ? <Image src={src} alt="" width={18} height={18} unoptimized className={id === "claude-code" ? "" : "dark:invert"}/> : <Cube aria-hidden="true"/>;
}
