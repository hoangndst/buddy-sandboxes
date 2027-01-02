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

export function hasHarnessLogo(id?: string) {
  return Boolean(id && logos[id.toLowerCase()]);
}

export function HarnessIcon({ id, className, size = 18 }: { id: string; className?: string; size?: number }) {
  const key = id.toLowerCase();
  const src = logos[key];
  const markClass = className ?? "size-[18px]";
  return src ? (
    <Image
      src={src}
      alt=""
      width={size}
      height={size}
      unoptimized
      className={
        colorIcons.has(key)
          ? `${markClass} shrink-0 object-contain`
          : `${markClass} shrink-0 object-contain dark:invert`
      }
    />
  ) : (
    <Cube aria-hidden="true" className={className} />
  );
}
