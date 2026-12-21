"use client";

import Image from "next/image";
import { Cube } from "@phosphor-icons/react";

const logos: Record<string, string> = {
  codex: "/codex.svg",
  claude: "/claude.svg",
  "claude-code": "/claude.svg",
  opencode: "/opencode.svg",
  hermes: "/hermes.svg",
  antigravity: "/antigravity.svg",
  agy: "/antigravity.svg",
};

const colorIcons = new Set(["claude", "claude-code", "antigravity", "agy"]);

export function HarnessIcon({ id }: { id: string }) {
  const key = id.toLowerCase();
  const src = logos[key];
  return src ? (
    <Image
      src={src}
      alt=""
      width={18}
      height={18}
      unoptimized
      className={
        colorIcons.has(key)
          ? "size-[18px] shrink-0 object-contain"
          : "size-[18px] shrink-0 object-contain dark:invert"
      }
    />
  ) : (
    <Cube aria-hidden="true" />
  );
}
