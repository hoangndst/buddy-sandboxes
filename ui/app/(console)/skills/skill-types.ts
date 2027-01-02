export type Skill = {
  id: string;
  name: string;
  namespace?: string;
  description?: string;
  content?: string;
  enabled: boolean;
  sourceType?: string;
  connectorSlug?: string;
  defaultForNamespace?: boolean;
  sourceRepo?: string;
  pinnedCommitSha?: string;
  subpath?: string;
  createdAt?: string;
  updatedAt: string;
};

export type SkillDraft = {
  name: string;
  description: string;
  content: string;
  enabled: boolean;
  connectorSlug: string;
  defaultForNamespace: boolean;
};

export const blankSkill: SkillDraft = { name: "", description: "", content: "", enabled: true, connectorSlug: "", defaultForNamespace: false };

// The gateway rejects request bodies over 256 KiB.
export const skillContentLimit = 250 * 1024;

export const skillImportStorageKey = "buddy:skill-import";

export const skillNamePattern = "[A-Za-z0-9][A-Za-z0-9._\\-]*";

export const starterSkills: SkillDraft[] = [
  {
    name: "code-review",
    description: "Review diffs for correctness and style",
    content:
      "# Code review\n\nReview the diff for correctness first, then style.\n\n- Flag behavior changes that lack tests.\n- Call out error paths that are silently ignored.\n- Keep comments short and actionable.",
    enabled: true,
    connectorSlug: "",
    defaultForNamespace: false,
  },
  {
    name: "pr-summary",
    description: "Summarize changes for reviewers",
    content:
      "# PR summary\n\nWrite a short summary for reviewers.\n\n- What changed and why.\n- Risky areas to look at first.\n- How it was tested.",
    enabled: true,
    connectorSlug: "",
    defaultForNamespace: false,
  },
  {
    name: "go-conventions",
    description: "Enforce repo Go conventions",
    content:
      "# Go conventions\n\nFollow the conventions already used in this repository.\n\n- Wrap errors with context using %w.\n- Pass context.Context as the first argument.\n- Keep exported identifiers documented.",
    enabled: true,
    connectorSlug: "",
    defaultForNamespace: false,
  },
];

export function skillPath(name: string) {
  return `/run/buddy/skills/${name.trim() || "<name>"}/SKILL.md`;
}

export function skillMarkdownBody(content: string) {
  const match = /^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/.exec(content);
  return match ? content.slice(match[0].length) : content;
}

export function skillStats(content: string) {
  const bytes = new TextEncoder().encode(content).length;
  const lines = content ? content.split("\n").length : 0;
  return { bytes, lines };
}

export function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1)} KB`;
}

// Reads name and description from SKILL.md front matter. The full file, front matter included, stays as content.
export function parseSkillMarkdown(text: string, fileName: string): SkillDraft {
  let name = "";
  let description = "";
  const frontMatter = /^---\r?\n([\s\S]*?)\r?\n---/.exec(text);
  if (frontMatter) {
    for (const line of frontMatter[1].split(/\r?\n/)) {
      const field = /^(name|description):\s*(.*)$/.exec(line);
      if (!field) continue;
      const value = field[2].trim().replace(/^["']|["']$/g, "");
      if (field[1] === "name") name = value;
      else description = value;
    }
  }
  if (!name) {
    const base = fileName.replace(/\.md$/i, "");
    name = /^skill$/i.test(base) ? "" : base;
  }
  return { name: name.replace(/[^A-Za-z0-9._-]+/g, "-"), description, content: text, enabled: true, connectorSlug: "", defaultForNamespace: false };
}
