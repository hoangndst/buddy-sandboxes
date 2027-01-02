"use client";
import { useRef } from "react";
import { UploadSimpleIcon } from "@phosphor-icons/react";
import { readGatewayError } from "@/lib/gateway-error";
import { resourceYaml } from "@/lib/resource-yaml";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { parseSkillMarkdown, skillContentLimit, type Skill, type SkillDraft } from "./skill-types";

export async function skillRequest(name: string | undefined, method: string, body?: object) {
  const response = await fetch("/api/gateway/skills" + (name ? "/" + encodeURIComponent(name) : ""), {
    method,
    headers: { "content-type": "application/json" },
    ...(body ? { body: JSON.stringify(body) } : {}),
  });
  if (response.status === 409) throw new Error("A skill with that name already exists. Choose another name.");
  if (!response.ok) throw new Error(await readGatewayError(response));
}

export async function copySkillYaml(skill: Skill) {
  try {
    await navigator.clipboard.writeText(
      resourceYaml("Skill", skill.name, { description: skill.description, content: skill.content, enabled: skill.enabled }),
    );
    toast.add({ title: "YAML copied", type: "success" });
  } catch {
    toast.add({ title: "Could not copy YAML", type: "error" });
  }
}

export function ImportSkillButton({
  onImport,
  variant = "outline",
  size = "default",
}: {
  onImport: (draft: SkillDraft) => void;
  variant?: "outline" | "ghost";
  size?: "default" | "sm";
}) {
  const input = useRef<HTMLInputElement>(null);
  async function readFile(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    if (file.size > skillContentLimit) {
      toast.add({ title: "File is too large", description: "Skills must be under 250 KB.", type: "error" });
      return;
    }
    try {
      onImport(parseSkillMarkdown(await file.text(), file.name));
    } catch {
      toast.add({ title: "Could not read file", type: "error" });
    }
  }
  return (
    <>
      <input ref={input} className="sr-only" type="file" accept=".md,text/markdown,text/plain" onChange={(event) => void readFile(event)} aria-label="Choose a SKILL.md file" tabIndex={-1} />
      <Button type="button" variant={variant} size={size} className="whitespace-nowrap" onClick={() => input.current?.click()}>
        <UploadSimpleIcon data-icon="inline-start" aria-hidden="true" />
        Import SKILL.md
      </Button>
    </>
  );
}
