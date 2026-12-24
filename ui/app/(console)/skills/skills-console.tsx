"use client";
import { useCallback, useEffect, useState } from "react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { resourceYaml } from "@/lib/resource-yaml";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from "@/components/ui/dialog";
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from "@/components/ui/alert-dialog";
import { DotsThreeIcon, PlusIcon } from "@phosphor-icons/react";
import { MarkdownContent } from "@/components/markdown-content";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { FieldGroup, Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Alert, AlertTitle } from "@/components/ui/alert";
import {
  Empty,
  EmptyContent,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "@/components/ui/empty";
import {
  Card,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { TableSkeleton } from "@/components/loading-content";
import { toast } from "@/components/ui/toast";
type Skill = {
  id: string;
  name: string;
  description?: string;
  content?: string;
  enabled: boolean;
  updatedAt: string;
};
type Draft = {
  name: string;
  description: string;
  content: string;
  enabled: boolean;
};
const blank: Draft = { name: "", description: "", content: "", enabled: true };

// Starter skills offered on an empty namespace. Selecting one prefills the create form.
const starterSkills: Draft[] = [
  {
    name: "code-review.md",
    description: "Review diffs for correctness and style",
    content:
      "# Code review\n\nReview the diff for correctness first, then style.\n\n- Flag behavior changes that lack tests.\n- Call out error paths that are silently ignored.\n- Keep comments short and actionable.",
    enabled: true,
  },
  {
    name: "pr-summary.md",
    description: "Summarize changes for reviewers",
    content:
      "# PR summary\n\nWrite a short summary for reviewers.\n\n- What changed and why.\n- Risky areas to look at first.\n- How it was tested.",
    enabled: true,
  },
  {
    name: "go-conventions.md",
    description: "Enforce repo Go conventions",
    content:
      "# Go conventions\n\nFollow the conventions already used in this repository.\n\n- Wrap errors with context using %w.\n- Pass context.Context as the first argument.\n- Keep exported identifiers documented.",
    enabled: true,
  },
];
export function SkillsConsole() {
  const [skills, setSkills] = useState<Skill[]>();
  const [error, setError] = useState("");
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<Skill>();
  const [draft, setDraft] = useState<Draft>(blank);
  const [formError, setFormError] = useState("");
  const [contentTab, setContentTab] = useState<"write" | "preview">("write");
  const [busy, setBusy] = useState(false);
  const [target, setTarget] = useState<Skill>();
  const refresh = useCallback(async (signal?: AbortSignal) => {
    const response = await gatewayClientFetch("/api/gateway/skills", {
      cache: "no-store",
      signal,
    });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const body = (await response.json()) as { skills: Skill[] | null };
    if (!signal?.aborted) {
      setSkills(body.skills ?? []);
      setError("");
    }
  }, []);
  useEffect(() => {
    const c = new AbortController();
    void Promise.resolve()
      .then(() => refresh(c.signal))
      .catch((e) => {
        if (!c.signal.aborted) setError(String(e));
      });
    return () => c.abort();
  }, [refresh]);
  function startFromTemplate(template: Draft) {
    setEditing(undefined);
    setContentTab("write");
    setDraft({ ...template });
    setFormError("");
    setOpen(true);
  }

  function edit(skill?: Skill, initialTab: "write" | "preview" = "write") {
    setEditing(skill);
    setContentTab(initialTab);
    setDraft(
      skill
        ? {
            name: skill.name,
            description: skill.description ?? "",
            content: skill.content ?? "",
            enabled: skill.enabled,
          }
        : blank,
    );
    setFormError("");
    setOpen(true);
  }
  async function mutate(
    name: string | undefined,
    method: string,
    body?: object,
  ) {
    const response = await fetch(
      "/api/gateway/skills" + (name ? "/" + encodeURIComponent(name) : ""),
      {
        method,
        headers: { "content-type": "application/json" },
        ...(body ? { body: JSON.stringify(body) } : {}),
      },
    );
    if (response.status === 409)
      throw new Error(
        "A skill with that name already exists. Choose another name.",
      );
    if (!response.ok) throw new Error(await readGatewayError(response));
  }
  return (
    <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-3xl font-medium tracking-tight">Skills</h1>
          <p className="mt-2 text-sm text-muted-foreground">
            Reusable instructions for agents in this namespace.
          </p>
        </div>
        <Button onClick={() => edit()}>
          <PlusIcon data-icon="inline-start" aria-hidden="true" />
          Create skill
        </Button>
      </header>
      {error ? (
        <Alert variant="destructive">
          <AlertTitle>{error}</AlertTitle>
          <Button
            variant="outline"
            onClick={() => void refresh().catch((e) => setError(String(e)))}
          >
            Retry
          </Button>
        </Alert>
      ) : !skills ? (
        <TableSkeleton label="Loading skills" />
      ) : skills.length ? (
        <div className="min-w-0 overflow-x-auto border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Description</TableHead>
              <TableHead>Enabled</TableHead>
              <TableHead>Updated</TableHead>
              <TableHead className="w-12 text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {skills.map((skill) => (
              <TableRow key={skill.id}>
                <TableCell>
                  <Button
                    type="button"
                    variant="link"
                    className="h-auto p-0 font-medium"
                    onClick={() => edit(skill, "preview")}
                  >
                    {skill.name}
                  </Button>
                </TableCell>
                <TableCell className="max-w-96 whitespace-normal wrap-anywhere">
                  {skill.description || "-"}
                </TableCell>
                <TableCell>
                  <Switch
                    aria-label={`Enable ${skill.name}`}
                    checked={skill.enabled}
                    disabled={busy}
                    onCheckedChange={async (enabled) => {
                      setBusy(true);
                      try {
                        await mutate(skill.name, "PATCH", { enabled });
                        await refresh();
                      } catch (e) {
                        toast.add({
                          title: "Could not update skill",
                          description: String(e),
                          type: "error",
                        });
                      } finally {
                        setBusy(false);
                      }
                    }}
                  />
                </TableCell>
                <TableCell>
                  {new Date(skill.updatedAt).toLocaleString()}
                </TableCell>
                <TableCell className="text-right">
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          aria-label={`Actions for ${skill.name}`}
                        />
                      }
                    >
                      <DotsThreeIcon weight="bold" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem onClick={() => edit(skill, "preview")}>
                        Preview
                      </DropdownMenuItem>
                      <DropdownMenuItem onClick={() => edit(skill, "write")}>
                        Edit
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onClick={async () => {
                          try {
                            await navigator.clipboard.writeText(
                              resourceYaml("Skill", skill.name, {
                                description: skill.description,
                                content: skill.content,
                                enabled: skill.enabled,
                              }),
                            );
                            toast.add({ title: "YAML copied", type: "success" });
                          } catch {
                            toast.add({
                              title: "Could not copy YAML",
                              type: "error",
                            });
                          }
                        }}
                      >
                        Copy YAML
                      </DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        disabled={busy}
                        onClick={() => setTarget(skill)}
                      >
                        Delete
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        </div>
      ) : (
        <>
          <Empty className="border">
            <EmptyHeader>
              <EmptyTitle>No skills yet</EmptyTitle>
              <EmptyDescription>
                Create a skill to share instructions across agents.
              </EmptyDescription>
            </EmptyHeader>
            <EmptyContent className="flex-row justify-center">
              <Button onClick={() => edit()}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                Create skill
              </Button>
            </EmptyContent>
          </Empty>
          <div className="grid gap-4 sm:grid-cols-3">
            {starterSkills.map((template) => (
              <Card key={template.name} size="sm">
                <CardHeader>
                  <CardTitle className="font-mono">{template.name}</CardTitle>
                  <CardDescription>{template.description}</CardDescription>
                </CardHeader>
                <CardFooter>
                  <Button
                    variant="link"
                    size="sm"
                    className="h-auto p-0"
                    onClick={() => startFromTemplate(template)}
                  >
                    Use template
                  </Button>
                </CardFooter>
              </Card>
            ))}
          </div>
          <p className="text-center font-mono text-xs text-muted-foreground">
            Skills are attached per agent in Agents, then Edit, then Skills.
          </p>
        </>
      )}
      <Dialog
        open={open}
        onOpenChange={(v) => {
          if (!busy) setOpen(v);
        }}
      >
        <DialogContent className="max-h-[90dvh] overflow-auto sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{editing ? "Edit skill" : "Create skill"}</DialogTitle>
          </DialogHeader>
          <form
            className="flex flex-col gap-6"
            onSubmit={async (e) => {
              e.preventDefault();
              if (busy) return;
              setBusy(true);
              setFormError("");
              try {
                const { name, ...body } = draft;
                await mutate(
                  editing?.name,
                  editing ? "PATCH" : "POST",
                  editing ? body : { name, ...body },
                );
                setOpen(false);
                await refresh();
              } catch (e) {
                setFormError(String(e));
              } finally {
                setBusy(false);
              }
            }}
          >
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="skill-name">Name</FieldLabel>
                <Input
                  id="skill-name"
                  required
                  disabled={!!editing || busy}
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="skill-description">Description</FieldLabel>
                <Textarea
                  id="skill-description"
                  value={draft.description}
                  onChange={(e) =>
                    setDraft({ ...draft, description: e.target.value })
                  }
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="skill-content">
                  Instructions (Markdown)
                </FieldLabel>
                <Tabs
                  value={contentTab}
                  onValueChange={(v) =>
                    setContentTab(v === "preview" ? "preview" : "write")
                  }
                >
                  <TabsList>
                    <TabsTrigger value="write">Write</TabsTrigger>
                    <TabsTrigger value="preview">Preview</TabsTrigger>
                  </TabsList>
                  <TabsContent value="write">
                    <Textarea
                      id="skill-content"
                      className="min-h-64 font-mono"
                      value={draft.content}
                      onChange={(e) =>
                        setDraft({ ...draft, content: e.target.value })
                      }
                    />
                  </TabsContent>
                  <TabsContent value="preview">
                    <div className="min-h-64 max-h-96 overflow-auto border bg-muted/40 p-4">
                      {draft.content.trim() ? (
                        <MarkdownContent content={draft.content} />
                      ) : (
                        <p className="text-sm text-muted-foreground">
                          Nothing to preview yet.
                        </p>
                      )}
                    </div>
                  </TabsContent>
                </Tabs>
              </Field>
              <Field orientation="horizontal">
                <Switch
                  id="skill-enabled"
                  checked={draft.enabled}
                  onCheckedChange={(enabled) => setDraft({ ...draft, enabled })}
                />
                <FieldLabel htmlFor="skill-enabled">Enabled</FieldLabel>
              </Field>
            </FieldGroup>
            {formError && (
              <Alert variant="destructive">
                <AlertTitle>{formError}</AlertTitle>
              </Alert>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={busy}
                onClick={() => setOpen(false)}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={busy}>
                Save skill
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      <AlertDialog
        open={!!target}
        onOpenChange={(v) => {
          if (!v && !busy) setTarget(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This removes the skill from this namespace.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
              onClick={async () => {
                if (!target) return;
                setBusy(true);
                try {
                  await mutate(target.name, "DELETE");
                  setTarget(undefined);
                  await refresh();
                } catch (e) {
                  toast.add({
                    title: "Could not delete skill",
                    description: String(e),
                    type: "error",
                  });
                } finally {
                  setBusy(false);
                }
              }}
            >
              Delete skill
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
