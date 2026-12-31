"use client";

import { TextSkeleton } from "@/components/loading-content";
import { readQueryValue, sandboxTabs } from "@/lib/query-state";
import { Fragment, useEffect, useRef, useState } from "react";
import { useSearchParams } from "next/navigation";
import {
  Archive,
  ArrowClockwise,
  ArrowLeft,
  MagnifyingGlass,
  CaretRight,
  DownloadSimple,
  UploadSimple,
} from "@phosphor-icons/react";
import { FileIcon, FolderIcon } from "@/lib/file-icons";
import { imageMimeForPath, WorkspaceImage } from "@/lib/workspace-image";
import { resolveWorkspacePath } from "@/lib/workspace-path";
import { Badge } from "@/components/ui/badge";
import {
  Breadcrumb,
  BreadcrumbEllipsis,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/copy-button";
import { Separator } from "@/components/ui/separator";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { MarkdownContent } from "@/components/markdown-content";
import { useHighlightedCode } from "@/hooks/use-highlighted-code";
import { readGatewayError } from "@/lib/gateway-error";
import { cn } from "@/lib/utils";
import { toast } from "@/components/ui/toast";
import { gatewayClientFetch } from "@/lib/gateway-client";

type FileEntry = {
  name: string;
  path: string;
  type: "file" | "dir" | "symlink";
  size: number;
  mode: string;
  modTime: string;
  isSymlink?: boolean;
};

type ListFilesResponse = { path: string; entries: FileEntry[]; truncated?: boolean };
type DirectoryState = { entries: FileEntry[]; truncated: boolean; loading: boolean; error?: string };
type ReadFileResponse = {
  path: string;
  size: number;
  mimeType: string;
  isBinary: boolean;
  truncated?: boolean;
  content?: string;
};

function formatSize(size: number) {
  if (size < 1024) return `${size} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = size / 1024;
  let unit = units[0];
  for (let index = 1; value >= 1024 && index < units.length; index += 1) {
    value /= 1024;
    unit = units[index];
  }
  return `${value.toFixed(value >= 10 ? 0 : 1)} ${unit}`;
}

function isMarkdownFile(name: string): boolean {
  return /\.(md|mdx|markdown)$/i.test(name.trim());
}

function codeLanguage(name: string) {
  const basename = name.split("/").pop()?.toLowerCase() ?? "";
  if (basename === "dockerfile") return "docker";
  const extension = basename.split(".").pop() ?? "";
  const languages: Record<string, string> = {
    bash: "bash", c: "c", cc: "cpp", cpp: "cpp", css: "css", diff: "diff", go: "go", h: "c", hpp: "cpp", html: "html", ini: "ini", js: "javascript", jsx: "jsx", json: "json", md: "markdown", mjs: "javascript", py: "python", rs: "rust", sh: "bash", sql: "sql", toml: "toml", ts: "typescript", tsx: "tsx", yml: "yaml", yaml: "yaml",
  };
  return languages[extension] ?? "text";
}

const languageLabels: Record<string, string> = {
  bash: "Shell", c: "C", cpp: "C++", css: "CSS", diff: "Diff", docker: "Dockerfile", go: "Go", html: "HTML", ini: "INI",
  javascript: "JavaScript", jsx: "JSX", json: "JSON", markdown: "Markdown", python: "Python", rust: "Rust", sql: "SQL",
  toml: "TOML", typescript: "TypeScript", tsx: "TSX", yaml: "YAML", text: "Plain text",
};

async function fetchDirectory(url: string, path: string, signal?: AbortSignal): Promise<ListFilesResponse> {
  const params = new URLSearchParams({ path });
  const response = await gatewayClientFetch(`${url}?${params}`, { cache: "no-store", signal });
  if (!response.ok) throw new Error(await readGatewayError(response));
  return response.json() as Promise<ListFilesResponse>;
}

export function SandboxFiles({
  name,
  rootPath,
  enabled,
  readOnly,
}: {
  name: string;
  rootPath: string;
  enabled: boolean;
  readOnly: boolean;
}) {
  const active = readQueryValue(useSearchParams().get("tab"), sandboxTabs, "overview") === "workspace";
  const [directories, setDirectories] = useState<Record<string, DirectoryState>>({});
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(["."]));
  const [activeDirectory, setActiveDirectory] = useState(".");
  const [selected, setSelected] = useState<FileEntry | null>(null);
  const [markdownMode, setMarkdownMode] = useState<"preview" | "raw">("preview");
  const [filter, setFilter] = useState("");
  const [dropTarget, setDropTarget] = useState<string | null>(null);
  const [previewState, setPreviewState] = useState<{ key: string; value?: ReadFileResponse; error?: string } | null>(null);
  const [refreshKey, setRefreshKey] = useState(0);
  const [uploading, setUploading] = useState<"file" | "archive" | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const archiveInput = useRef<HTMLInputElement>(null);

  const sandboxPath = `/api/gateway/sandboxes/${encodeURIComponent(name)}/files`;
  const displayRoot = rootPath.replace(/\/+$/, "") || "/";
  const root = directories["."];
  const loading = active && enabled && !root;
  const pathSegments = activeDirectory === "." ? [] : activeDirectory.split("/");
  const collapsedSegments = pathSegments.length > 2 ? pathSegments.slice(0, -2) : [];
  const visibleSegments = pathSegments.length > 2 ? pathSegments.slice(-2) : pathSegments;
  const currentWorkspacePath = activeDirectory === "."
    ? displayRoot
    : `${displayRoot === "/" ? "" : displayRoot}/${activeDirectory}`;
  const previewKey = selected ? `${selected.path}:${refreshKey}` : "";
  const currentPreview = previewState?.key === previewKey ? previewState : null;
  const preview = currentPreview?.value ?? null;
  const isMarkdown = selected?.type === "file" && isMarkdownFile(selected.name);
  const highlightedLines = useHighlightedCode(preview?.content ?? "", codeLanguage(selected?.name ?? ""));
  const previewError = currentPreview?.error ?? "";
  const previewLoading = active && enabled && selected?.type === "file" && !currentPreview;

  useEffect(() => {
    if (!active || !enabled || root) return;
    const controller = new AbortController();
    void fetchDirectory(sandboxPath, ".", controller.signal)
      .then((result) => {
        setDirectories((current) => ({
          ...current,
          ".": { entries: result.entries ?? [], truncated: Boolean(result.truncated), loading: false },
        }));
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) {
          const message = cause instanceof Error ? cause.message : "Could not load workspace files.";
          setDirectories((current) => ({
            ...current,
            ".": { entries: [], truncated: false, loading: false, error: message },
          }));
          toast.add({ title: "Could not load workspace files", description: message, type: "error" });
        }
      });
    return () => controller.abort();
  }, [active, enabled, root, sandboxPath]);

  useEffect(() => {
    if (!active || !enabled || !selected || selected.type !== "file") return;
    const controller = new AbortController();
    const params = new URLSearchParams({ path: selected.path });
    void gatewayClientFetch(`${sandboxPath}/content?${params}`, { cache: "no-store", signal: controller.signal })
      .then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
        return response.json() as Promise<ReadFileResponse>;
      })
      .then((value) => setPreviewState({ key: previewKey, value }))
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) {
          const message = cause instanceof Error ? cause.message : "Could not preview this file.";
          setPreviewState({ key: previewKey, error: message });
          toast.add({ title: "Could not preview this file", description: message, type: "error" });
        }
      });
    return () => controller.abort();
  }, [active, enabled, previewKey, sandboxPath, selected]);

  function loadDirectory(path: string, force = false) {
    if (!force && ((directories[path] && !directories[path].error) || !path)) return;
    setDirectories((current) => ({
      ...current,
      [path]: { entries: current[path]?.entries ?? [], truncated: current[path]?.truncated ?? false, loading: true },
    }));
    void fetchDirectory(sandboxPath, path)
      .then((result) => {
        setDirectories((current) => ({
          ...current,
          [path]: { entries: result.entries ?? [], truncated: Boolean(result.truncated), loading: false },
        }));
      })
      .catch((cause: unknown) => {
        const message = cause instanceof Error ? cause.message : "Could not load this directory.";
        setDirectories((current) => ({
          ...current,
          [path]: {
            entries: current[path]?.entries ?? [],
            truncated: current[path]?.truncated ?? false,
            loading: false,
            error: message,
          },
        }));
        toast.add({ title: "Could not load folder", description: message, type: "error" });
      });
  }

  function setFolderOpen(path: string, open: boolean) {
    setExpanded((current) => {
      const next = new Set(current);
      if (open) next.add(path);
      else next.delete(path);
      return next;
    });
    if (open) {
      setActiveDirectory(path);
      setSelected(null);
      if (!directories[path] || directories[path].error) loadDirectory(path);
    }
  }

  function refreshTree() {
    setDirectories({});
    for (const path of expanded) {
      if (path !== ".") loadDirectory(path, true);
    }
    setRefreshKey((key) => key + 1);
  }

  function renderTree(path: string, depth = 0): React.ReactNode {
    const query = filter.trim().toLowerCase();
    // Folders always stay visible so matching files inside them can be reached.
    const entries = (directories[path]?.entries ?? []).filter(
      (entry) => !query || entry.type === "dir" || entry.name.toLowerCase().includes(query),
    );
    return (
      <ul className="flex flex-col">
        {entries.map((entry) => {
          const isDirectory = entry.type === "dir";
          const isExpanded = expanded.has(entry.path);
          const isSelected = selected?.path === entry.path || (isDirectory && activeDirectory === entry.path);
          const isUnavailable = entry.type === "symlink";
          if (!isDirectory) {
            return (
              <li key={entry.path}>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={isUnavailable}
                  title={isUnavailable ? "Symbolic links cannot be opened" : undefined}
                  aria-current={selected?.path === entry.path ? "true" : undefined}
                  onClick={() => {
                    setSelected(entry);
                    setActiveDirectory(path);
                    setMarkdownMode("preview");
                  }}
                  className={cn("h-7 w-full min-w-0 justify-start gap-2 pl-3 text-left", isSelected && "bg-muted")}
                >
                  <span className="w-4 shrink-0" aria-hidden="true" />
                  <FileIcon name={entry.name} />
                  <span className="min-w-0 flex-1 truncate">{entry.name}</span>
                  {isUnavailable ? <Badge variant="outline">Link</Badge> : <span className="shrink-0 text-muted-foreground">{formatSize(entry.size)}</span>}
                </Button>
              </li>
            );
          }

          return (
            <li
              key={entry.path}
              onDragOver={(event) => handleFileDragOver(event, entry.path)}
              onDragLeave={(event) => handleFileDragLeave(event, entry.path)}
              onDrop={(event) => handleFileDrop(event, entry.path)}
            >
              <Collapsible open={isExpanded} onOpenChange={(open) => setFolderOpen(entry.path, open)}>
                <CollapsibleTrigger
                  style={
                    isExpanded
                      ? { top: depth * 28, zIndex: Math.max(1, 20 - depth) }
                      : undefined
                  }
                  render={<Button variant="ghost" size="sm" className={cn("h-7 w-full justify-start gap-2 text-left", isExpanded && "sticky border-b border-(color:--tree-divider) bg-card", isSelected && "bg-muted", dropTarget === entry.path && "ring-1 ring-primary")} />}
                  aria-current={isSelected ? "true" : undefined}
                  className="w-full"
                >
                  <CaretRight aria-hidden="true" className={`shrink-0 transition-transform ${isExpanded ? "rotate-90" : ""}`} />
                  <FolderIcon name={entry.name} open={isExpanded} />
                  <span className="min-w-0 flex-1 truncate">{entry.name}</span>
                  {dropTarget === entry.path && <span className="text-[10px] text-primary">Drop here</span>}
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <div className="ml-4 border-l pl-2">
                    {directories[entry.path]?.error ? null : directories[entry.path]?.loading && !directories[entry.path]?.entries.length ? (
                      <TextSkeleton label="Loading folder" />
                    ) : directories[entry.path]?.entries.length ? (
                      renderTree(entry.path, depth + 1)
                    ) : (
                      <p className="px-3 py-2 text-xs text-muted-foreground">This folder is empty.</p>
                    )}
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </li>
          );
        })}
      </ul>
    );
  }

  function downloadSelected() {
    if (!selected) return;
    const params = new URLSearchParams({ path: selected.path, download: "true" });
    const anchor = document.createElement("a");
    anchor.href = `${sandboxPath}/content?${params}`;
    anchor.download = selected.name;
    anchor.click();
  }

  function openDirectory(path: string) {
    setActiveDirectory(path);
    setSelected(null);
  }

  async function uploadFile(event: React.ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const file = input.files?.[0];
    if (!file) return;
    input.value = "";
    await uploadWorkspaceFile(file, activeDirectory);
  }

  async function uploadWorkspaceFile(file: File, directory: string) {
    if (readOnly || uploading) return;
    const path = directory === "." ? file.name : `${directory}/${file.name}`;
    const destination = directory === "." ? displayRoot : `${displayRoot === "/" ? "" : displayRoot}/${directory}`;
    const params = new URLSearchParams({ path });
    setUploading("file");
    try {
      const request = fetch(`${sandboxPath}/content?${params}`, {
        method: "PUT",
        headers: { "content-type": file.type || "application/octet-stream" },
        body: file,
      }).then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
      });
      await toast.promise(request, {
        loading: { title: file.name, description: `Uploading to ${destination}`, type: "loading", timeout: 0, data: { attachment: true } },
        success: { title: file.name, description: `Uploaded to ${destination}`, type: "success", data: { attachment: true } },
        error: (cause) => ({ title: file.name, description: cause instanceof Error ? cause.message : "Upload failed.", type: "error", data: { attachment: true } }),
      });
      loadDirectory(directory, true);
      setRefreshKey((key) => key + 1);
    } catch {
      // toast.promise displays the upload error.
    } finally {
      setUploading(null);
    }
  }

  function handleFileDragOver(event: React.DragEvent<HTMLElement>, directory: string) {
    if (!Array.from(event.dataTransfer.types).includes("Files")) return;
    event.preventDefault();
    event.stopPropagation();
    if (!readOnly && !uploading) setDropTarget(directory);
  }

  function handleFileDragLeave(event: React.DragEvent<HTMLElement>, directory: string) {
    event.stopPropagation();
    if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
      setDropTarget((current) => current === directory ? null : current);
    }
  }

  function handleFileDrop(event: React.DragEvent<HTMLElement>, directory: string) {
    if (!Array.from(event.dataTransfer.types).includes("Files")) return;
    event.preventDefault();
    event.stopPropagation();
    setDropTarget(null);
    if (readOnly) {
      toast.add({ title: "Workspace is read-only", type: "error" });
      return;
    }
    if (uploading) return;
    const files = Array.from(event.dataTransfer.files);
    if (files.length !== 1) {
      toast.add({ title: "Drop one file at a time", type: "warning" });
      return;
    }
    void uploadWorkspaceFile(files[0], directory);
  }

  async function uploadArchive(event: React.ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const archive = input.files?.[0];
    if (!archive) return;
    const params = new URLSearchParams({ path: currentWorkspacePath });
    setUploading("archive");
    try {
      const request = fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/upload?${params}`, {
        method: "POST",
        headers: { "content-type": "application/x-tar" },
        body: archive,
      }).then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
      });
      await toast.promise(request, {
        loading: { title: archive.name, description: `Uploading to ${currentWorkspacePath}`, type: "loading", timeout: 0, data: { attachment: true } },
        success: { title: archive.name, description: `Uploaded to ${currentWorkspacePath}`, type: "success", data: { attachment: true } },
        error: (cause) => ({ title: archive.name, description: cause instanceof Error ? cause.message : "Archive upload failed.", type: "error", data: { attachment: true } }),
      });
      const destination = activeDirectory;
      const isDestinationDescendant = (path: string) => destination === "." ? path !== "." : path.startsWith(`${destination}/`);
      setDirectories((current) => {
        const next = { ...current };
        for (const path of Object.keys(current)) {
          if (path === destination || isDestinationDescendant(path)) delete next[path];
        }
        return next;
      });
      const expandedDestinationPaths = [...expanded].filter((path) => path === destination || isDestinationDescendant(path));
      if (!expandedDestinationPaths.includes(destination)) expandedDestinationPaths.push(destination);
      for (const path of expandedDestinationPaths) loadDirectory(path, true);
      setRefreshKey((key) => key + 1);
    } catch {
      // toast.promise displays the upload error.
    } finally {
      setUploading(null);
      input.value = "";
    }
  }

  function downloadWorkspace() {
    const params = new URLSearchParams({ workspaceRoot: "true" });
    const anchor = document.createElement("a");
    anchor.href = `/api/gateway/sandboxes/${encodeURIComponent(name)}/download?${params}`;
    anchor.download = `${name}-workspace.tar`;
    anchor.click();
  }

  if (!enabled) {
    return (
      <Card>
        <CardHeader><CardTitle>Workspace</CardTitle></CardHeader>
        <CardContent>
          <Empty>
            <EmptyHeader>
              <EmptyTitle>Sandbox is not running</EmptyTitle>
              <EmptyDescription>Start the sandbox to browse its workspace files.</EmptyDescription>
            </EmptyHeader>
          </Empty>
        </CardContent>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader className="border-b">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-1 items-center gap-2 font-mono text-xs">
            <CardTitle className="sr-only">Workspace</CardTitle>
          <Breadcrumb className="min-w-0 flex-1 overflow-hidden">
            <BreadcrumbList className="flex-nowrap overflow-hidden">
              <BreadcrumbItem className="min-w-0">
                {pathSegments.length ? (
                  <BreadcrumbLink render={<button type="button" onClick={() => openDirectory(".")} />} className="max-w-36 truncate whitespace-nowrap">
                    {displayRoot}
                  </BreadcrumbLink>
                ) : <BreadcrumbPage className="max-w-40 truncate whitespace-nowrap">{displayRoot}</BreadcrumbPage>}
              </BreadcrumbItem>
              {collapsedSegments.length > 0 && (
                <>
                  <BreadcrumbSeparator className="shrink-0" />
                  <BreadcrumbItem className="shrink-0">
                    <DropdownMenu>
                      <DropdownMenuTrigger
                        aria-label="Show parent folders"
                        className="flex items-center rounded-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring"
                      >
                        <BreadcrumbEllipsis className="size-4" />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="start">
                        {collapsedSegments.map((segment, index) => {
                          const segPath = pathSegments.slice(0, index + 1).join("/");
                          return (
                            <DropdownMenuItem
                              key={segPath}
                              onClick={() => openDirectory(segPath)}
                            >
                              <FolderIcon name={segment} className="size-3.5" />
                              <span className="font-mono text-xs">{segment}</span>
                            </DropdownMenuItem>
                          );
                        })}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </BreadcrumbItem>
                </>
              )}
              {visibleSegments.map((segment, index) => {
                const absoluteIndex = collapsedSegments.length + index;
                const path = pathSegments.slice(0, absoluteIndex + 1).join("/");
                const current = absoluteIndex === pathSegments.length - 1;
                return (
                  <Fragment key={path}>
                    <BreadcrumbSeparator className="shrink-0" />
                    <BreadcrumbItem className={current ? "shrink-0" : "min-w-0"}>
                      {current ? (
                        <BreadcrumbPage className="whitespace-nowrap">{segment}</BreadcrumbPage>
                      ) : (
                        <BreadcrumbLink render={<button type="button" onClick={() => openDirectory(path)} />} className="max-w-32 truncate whitespace-nowrap">
                          {segment}
                        </BreadcrumbLink>
                      )}
                    </BreadcrumbItem>
                  </Fragment>
                );
              })}
            </BreadcrumbList>
          </Breadcrumb>
            {readOnly && <Badge variant="outline">Read only</Badge>}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <InputGroup className="w-full sm:w-56">
              <InputGroupAddon>
                <MagnifyingGlass aria-hidden="true" />
              </InputGroupAddon>
              <InputGroupInput
                value={filter}
                onChange={(event) => setFilter(event.target.value)}
                placeholder="Filter files…"
                aria-label="Filter loaded files"
              />
            </InputGroup>
            <input ref={fileInput} className="sr-only" type="file" onChange={uploadFile} aria-label="Choose a file to upload" />
            <input ref={archiveInput} className="sr-only" type="file" accept=".tar,application/x-tar" onChange={uploadArchive} aria-label="Choose a tar archive to upload" />
            <Button variant="outline" size="xs" disabled={loading || Boolean(uploading) || readOnly} onClick={() => fileInput.current?.click()}>
              <UploadSimple data-icon="inline-start" aria-hidden="true" />
              {uploading === "file" ? "Uploading…" : "Upload file"}
            </Button>
            <Button variant="outline" size="xs" disabled={loading || Boolean(uploading) || readOnly} onClick={() => archiveInput.current?.click()}>
              <Archive data-icon="inline-start" aria-hidden="true" />
              {uploading === "archive" ? "Uploading…" : "Upload archive"}
            </Button>
            <Button variant="outline" size="xs" onClick={downloadWorkspace}>
              <DownloadSimple data-icon="inline-start" aria-hidden="true" />
              Download
            </Button>
            <Button variant="outline" size="xs" disabled={loading || Boolean(uploading)} onClick={refreshTree}>
              <ArrowClockwise data-icon="inline-start" aria-hidden="true" />
              Refresh
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className="grid min-w-0 gap-4 pt-0 lg:grid-cols-[minmax(15rem,0.85fr)_minmax(0,1.4fr)]">
        <section
          aria-label="Workspace file tree"
          className={cn("min-w-0", selected?.type === "file" && "hidden lg:block")}
        >
          <div
            className={cn("flex h-[min(60vh,34rem)] min-h-40 flex-col overflow-hidden rounded-lg border", dropTarget === activeDirectory && "ring-1 ring-primary")}
            onDragOver={(event) => handleFileDragOver(event, activeDirectory)}
            onDragLeave={(event) => handleFileDragLeave(event, activeDirectory)}
            onDrop={(event) => handleFileDrop(event, activeDirectory)}
          >
            <div className="min-h-0 flex-1 overflow-auto p-(--tree-inset)">
            {root?.error ? (
              <Empty className="min-h-40"><EmptyHeader><EmptyTitle>Workspace unavailable</EmptyTitle></EmptyHeader></Empty>
            ) : loading ? (
              <TextSkeleton label="Loading files" />
            ) : (directories["."]?.entries.length ?? 0) > 0 ? (
              renderTree(".")
            ) : (
              <Empty className="min-h-40">
                <EmptyHeader>
                  <EmptyTitle>This workspace is empty</EmptyTitle>
                </EmptyHeader>
              </Empty>
            )}
            </div>
            {directories[activeDirectory]?.truncated && <p className="border-t px-3 py-2 text-xs text-muted-foreground">First 1,000 entries shown.</p>}
          </div>
        </section>

        <section
          aria-label="File preview"
          className={cn("min-w-0", selected?.type !== "file" && "hidden lg:block")}
        >
          <div className="flex h-[min(60vh,34rem)] min-h-40 min-w-0 flex-col overflow-hidden rounded-lg border bg-background">
            {selected?.type === "file" && (
              <div className="sticky top-0 z-20 flex shrink-0 items-center justify-between gap-2 border-b bg-card px-3 py-2 text-xs text-muted-foreground">
                <div className="flex min-w-0 items-center gap-2">
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    className="shrink-0 lg:hidden"
                    aria-label="Back to file tree"
                    title="Back to files"
                    onClick={() => setSelected(null)}
                  >
                    <ArrowLeft aria-hidden="true" />
                  </Button>
                  <span className="max-w-[min(50vw,24rem)] truncate font-medium text-foreground">{selected.name}</span>
                  <span className="shrink-0">{formatSize(preview?.size ?? selected.size)}</span>
                  {preview && !preview.isBinary && <Badge variant="outline" className="shrink-0">{languageLabels[codeLanguage(selected.name)] ?? "Plain text"}</Badge>}
                  {preview?.truncated && <Badge variant="outline">Preview limited to 1 MiB</Badge>}
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  {isMarkdown && preview && !preview.isBinary && (
                    <ToggleGroup
                      aria-label="Markdown view mode"
                      variant="outline"
                      size="sm"
                      spacing={0}
                      value={[markdownMode]}
                      onValueChange={(values) => {
                        const next = values[0];
                        if (next === "preview" || next === "raw") setMarkdownMode(next);
                      }}
                    >
                      <ToggleGroupItem value="preview">Preview</ToggleGroupItem>
                      <ToggleGroupItem value="raw">Raw</ToggleGroupItem>
                    </ToggleGroup>
                  )}
                  {preview && !preview.isBinary && preview.content !== undefined && (
                    <CopyButton value={preview.content} label="File contents" />
                  )}
                  <Button variant="outline" size="icon-xs" aria-label="Download file" title="Download file" onClick={downloadSelected}>
                    <DownloadSimple aria-hidden="true" />
                  </Button>
                </div>
              </div>
            )}
            {previewError ? (
              <Empty className="min-h-40"><EmptyHeader><EmptyTitle>Preview unavailable</EmptyTitle></EmptyHeader></Empty>
            ) : previewLoading ? (
              <TextSkeleton label="Loading preview" />
            ) : selected?.type === "file" && imageMimeForPath(selected.path) ? (
              <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-4 overflow-auto p-6">
                <WorkspaceImage
                  sandboxName={name}
                  path={selected.path}
                  alt={selected.name}
                  className="max-h-full max-w-full rounded-md"
                />
                <Button type="button" variant="outline" size="sm" onClick={downloadSelected}>
                  <DownloadSimple data-icon="inline-start" aria-hidden="true" />
                  Download
                </Button>
              </div>
            ) : preview?.isBinary ? (
              <Empty className="min-h-0 flex-1">
                <EmptyHeader><EmptyTitle>Binary file</EmptyTitle><EmptyDescription>{preview.mimeType}</EmptyDescription></EmptyHeader>
              </Empty>
            ) : preview ? (
              isMarkdown && markdownMode === "preview" ? (
                <div className="min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden p-4">
                  <MarkdownContent
                    content={preview.content ?? ""}
                    className="max-w-none text-sm"
                    allowSafeHtml
                    onOpenRelativeLink={(href) => {
                      const target = selected ? resolveWorkspacePath(selected.path, href) : null;
                      if (!target) return;
                      const name = target.split("/").pop() ?? target;
                      const parent = target.includes("/") ? target.slice(0, target.lastIndexOf("/")) : ".";
                      setSelected({
                        name,
                        path: target,
                        type: "file",
                        size: 0,
                        mode: "",
                        modTime: "",
                      });
                      setActiveDirectory(parent);
                      setMarkdownMode("preview");
                    }}
                    renderRelativeImage={(src, alt, imgProps) => {
                      const target = selected ? resolveWorkspacePath(selected.path, src) : null;
                      const label = alt?.trim() || (target?.split("/").pop() ?? src);
                      if (!target) {
                        return <span className="text-xs text-muted-foreground">{label}</span>;
                      }
                      return (
                        <WorkspaceImage
                          sandboxName={name}
                          path={target}
                          alt={label}
                          width={imgProps?.width}
                          height={imgProps?.height}
                          onClick={() => {
                            const fileName = target.split("/").pop() ?? target;
                            const parent = target.includes("/") ? target.slice(0, target.lastIndexOf("/")) : ".";
                            setSelected({
                              name: fileName,
                              path: target,
                              type: "file",
                              size: 0,
                              mode: "",
                              modTime: "",
                            });
                            setActiveDirectory(parent);
                            setMarkdownMode("preview");
                          }}
                        />
                      );
                    }}
                  />
                </div>
              ) : (
                <div className="min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden py-2 font-mono text-xs leading-relaxed">
                  {highlightedLines.map((line, index) => (
                    <div key={index} className="flex min-w-0 items-start gap-3 px-3">
                      <span
                        aria-hidden="true"
                        className="w-8 shrink-0 select-none text-right tabular-nums text-muted-foreground/70"
                      >
                        {index + 1}
                      </span>
                      <span className="min-w-0 flex-1 whitespace-pre-wrap break-words wrap-anywhere">
                        {line === "" || (Array.isArray(line) && line.length === 0) ? "\n" : line}
                      </span>
                    </div>
                  ))}
                </div>
              )
            ) : (
              <Empty className="h-full min-h-40">
                <EmptyHeader><EmptyTitle>Select a file</EmptyTitle></EmptyHeader>
              </Empty>
            )}
            {selected?.type === "file" && preview && !preview.isBinary && (
              <>
                <Separator />
                <div className="flex shrink-0 items-center justify-between gap-3 px-3 py-1.5 font-mono text-xs text-muted-foreground">
                  <span className="min-w-0 truncate">{selected.path}</span>
                  <span className="shrink-0 tabular-nums">
                    {highlightedLines.length.toLocaleString()} lines
                  </span>
                </div>
              </>
            )}
          </div>
        </section>
      </CardContent>
    </Card>
  );
}
