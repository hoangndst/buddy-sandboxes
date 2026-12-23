"use client";

import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowsClockwise,
  CaretDown,
  CaretRight,
  Copy,
  DotsThree,
  DownloadSimple,
  MagnifyingGlass,
  SidebarSimple,
  X,
} from "@phosphor-icons/react";
import { FileIcon, FolderIcon } from "@/lib/file-icons";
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
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import {
  ResizableHandle,
  ResizablePanel,
  ResizablePanelGroup,
} from "@/components/ui/resizable";
import { TextSkeleton } from "@/components/loading-content";
import { MarkdownContent } from "@/components/markdown-content";
import { imageMimeForPath, WorkspaceImage } from "@/lib/workspace-image";
import { resolveWorkspacePath } from "@/lib/workspace-path";
import { toast } from "@/components/ui/toast";
import { useHighlightedCode } from "@/hooks/use-highlighted-code";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { cn } from "@/lib/utils";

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

const SLEEPING_STATES = new Set(["idle_cold", "suspended", "sleeping", "none"]);

function isMarkdownFile(name: string): boolean {
  return /\.(md|mdx|markdown)$/i.test(name.trim());
}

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

function codeLanguage(name: string) {
  const basename = name.split("/").pop()?.toLowerCase() ?? "";
  if (basename === "dockerfile") return "docker";
  const extension = basename.split(".").pop() ?? "";
  const languages: Record<string, string> = {
    bash: "bash",
    c: "c",
    cc: "cpp",
    cpp: "cpp",
    css: "css",
    diff: "diff",
    go: "go",
    h: "c",
    hpp: "cpp",
    html: "html",
    ini: "ini",
    js: "javascript",
    jsx: "jsx",
    json: "json",
    md: "markdown",
    mjs: "javascript",
    py: "python",
    rs: "rust",
    sh: "bash",
    sql: "sql",
    toml: "toml",
    ts: "typescript",
    tsx: "tsx",
    yml: "yaml",
    yaml: "yaml",
  };
  return languages[extension] ?? "text";
}

function isUnavailableError(
  status: number | undefined,
  message: string,
  isFilePreview = false,
): boolean {
  if (!isFilePreview && status === 404) return true;
  if (status === 409 || status === 502 || status === 503) return true;
  const lower = message.toLowerCase();
  return (
    lower.includes("not running") ||
    lower.includes("sleeping") ||
    lower.includes("suspended") ||
    lower.includes("unavailable") ||
    lower.includes("no pod")
  );
}

async function fetchDirectory(
  url: string,
  path: string,
  signal?: AbortSignal,
): Promise<ListFilesResponse> {
  const params = new URLSearchParams({ path });
  const response = await gatewayClientFetch(`${url}?${params}`, {
    cache: "no-store",
    signal,
  });
  if (!response.ok) {
    const message = await readGatewayError(response);
    const err = new Error(message) as Error & { status?: number };
    err.status = response.status;
    throw err;
  }
  return response.json() as Promise<ListFilesResponse>;
}

export function WorkspaceExplorer({
  sandboxName,
  warmState,
  workspaceLabel = "workspace",
  rootPath,
  mobile = false,
  onClose,
}: {
  sandboxName?: string;
  warmState?: string;
  workspaceLabel?: string;
  rootPath?: string;
  mobile?: boolean;
  onClose?: () => void;
}) {
  const [directories, setDirectories] = useState<Record<string, DirectoryState>>({});
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(["."]));
  const [activeDirectory, setActiveDirectory] = useState(".");
  const [selected, setSelected] = useState<FileEntry | null>(null);
  const [previewState, setPreviewState] = useState<{
    key: string;
    value?: ReadFileResponse;
    error?: string;
    sleeping?: boolean;
  } | null>(null);
  const [refreshKey, setRefreshKey] = useState(0);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [rootExpanded, setRootExpanded] = useState(true);
  const [mobileView, setMobileView] = useState<"tree" | "viewer">("tree");
  const [searchOpen, setSearchOpen] = useState(false);
  const [filterText, setFilterText] = useState("");
  const [markdownMode, setMarkdownMode] = useState<"preview" | "raw">("preview");
  const [sleepingCycle, setSleepingCycle] = useState<string | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const dirControllersRef = useRef<Map<string, AbortController>>(new Map());

  const resolvedSandbox = sandboxName?.trim() || "";
  const sandboxPath = resolvedSandbox
    ? `/api/gateway/sandboxes/${encodeURIComponent(resolvedSandbox)}/files`
    : "";
  const normalizedWarmState = (warmState ?? "").trim().toLowerCase();
  const displayRoot = (rootPath ?? "/workspace").replace(/\/+$/, "") || "/";
  const cycleKey = `${resolvedSandbox}:${normalizedWarmState}:${refreshKey}`;
  const isWarmSleeping =
    !resolvedSandbox || SLEEPING_STATES.has(normalizedWarmState);
  const sleeping = isWarmSleeping || sleepingCycle === cycleKey;

  const root = directories["."];
  const loadingRoot = !sleeping && !root;
  const previewKey = selected ? `${sandboxName}:${selected.path}:${refreshKey}` : "";
  const currentPreview = previewState?.key === previewKey ? previewState : null;
  const preview = currentPreview?.value ?? null;
  const previewError = currentPreview?.error ?? "";
  const previewLoading =
    !sleeping && selected?.type === "file" && !currentPreview;
  const isMarkdown = selected?.type === "file" && isMarkdownFile(selected.name);
  const highlightedLines = useHighlightedCode(
    preview?.content ?? "",
    codeLanguage(selected?.name ?? ""),
  );

  const normalizedFilter = filterText.trim().toLowerCase();

  const abortAllDirectories = useCallback(() => {
    for (const controller of dirControllersRef.current.values()) {
      controller.abort();
    }
    dirControllersRef.current.clear();
  }, []);

  useEffect(() => {
    return () => {
      abortAllDirectories();
    };
  }, [abortAllDirectories, sandboxName]);

  const loadDirectory = useCallback(
    (path: string, force = false) => {
      if (!path) return;
      if (!force && dirControllersRef.current.has(path)) return;
      const existing = dirControllersRef.current.get(path);
      if (existing) existing.abort();

      const controller = new AbortController();
      dirControllersRef.current.set(path, controller);
      setDirectories((current) => ({
        ...current,
        [path]: {
          entries: current[path]?.entries ?? [],
          truncated: current[path]?.truncated ?? false,
          loading: true,
        },
      }));

      void fetchDirectory(sandboxPath, path, controller.signal)
        .then((result) => {
          if (controller.signal.aborted) return;
          setSleepingCycle((current) => (current === cycleKey ? null : current));
          setDirectories((current) => ({
            ...current,
            [path]: {
              entries: result.entries ?? [],
              truncated: Boolean(result.truncated),
              loading: false,
            },
          }));
        })
        .catch((cause: unknown) => {
          if (controller.signal.aborted) return;
          const status = (cause as { status?: number })?.status;
          const message =
            cause instanceof Error ? cause.message : "Could not load folder.";
          if (path === "." && isUnavailableError(status, message)) {
            setSleepingCycle(cycleKey);
          }
          setDirectories((current) => ({
            ...current,
            [path]: {
              entries: current[path]?.entries ?? [],
              truncated: current[path]?.truncated ?? false,
              loading: false,
              error: message,
            },
          }));
        })
        .finally(() => {
          if (dirControllersRef.current.get(path) === controller) {
            dirControllersRef.current.delete(path);
          }
        });
    },
    [sandboxPath, cycleKey],
  );

  useEffect(() => {
    if (isWarmSleeping || !sandboxPath) return;
    const controller = new AbortController();
    void fetchDirectory(sandboxPath, ".", controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setSleepingCycle((current) => (current === cycleKey ? null : current));
        setDirectories((current) => ({
          ...current,
          ".": {
            entries: result.entries ?? [],
            truncated: Boolean(result.truncated),
            loading: false,
          },
        }));
      })
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return;
        const status = (cause as { status?: number })?.status;
        const message =
          cause instanceof Error
            ? cause.message
            : "Could not load workspace files.";
        if (isUnavailableError(status, message)) {
          setSleepingCycle(cycleKey);
        }
        setDirectories((current) => ({
          ...current,
          ".": { entries: [], truncated: false, loading: false, error: message },
        }));
      });
    return () => controller.abort();
  }, [isWarmSleeping, sandboxPath, cycleKey]);

  useEffect(() => {
    if (isWarmSleeping || !sandboxPath || !selected || selected.type !== "file") return;
    const controller = new AbortController();
    const params = new URLSearchParams({ path: selected.path });
    void gatewayClientFetch(`${sandboxPath}/content?${params}`, {
      cache: "no-store",
      signal: controller.signal,
    })
      .then(async (response) => {
        if (!response.ok) {
          const message = await readGatewayError(response);
          const err = new Error(message) as Error & { status?: number };
          err.status = response.status;
          throw err;
        }
        return response.json() as Promise<ReadFileResponse>;
      })
      .then((value) => {
        if (controller.signal.aborted) return;
        setSleepingCycle((current) => (current === cycleKey ? null : current));
        setPreviewState({ key: previewKey, value });
      })
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return;
        const status = (cause as { status?: number })?.status;
        const rawMessage =
          cause instanceof Error
            ? cause.message
            : "Could not preview this file.";
        const unavailable = isUnavailableError(status, rawMessage, true);
        if (unavailable) setSleepingCycle(cycleKey);
        const message =
          status === 404 ? "File not found or was deleted." : rawMessage;
        setPreviewState({
          key: previewKey,
          error: message,
          sleeping: unavailable,
        });
      });
    return () => controller.abort();
  }, [isWarmSleeping, previewKey, sandboxPath, selected, cycleKey]);

  useEffect(() => {
    if (searchOpen && sidebarOpen) {
      searchInputRef.current?.focus();
    }
  }, [searchOpen, sidebarOpen]);

  const breadcrumbSegments = useMemo(() => {
    if (selected?.path) {
      return selected.path.split("/").filter(Boolean);
    }
    if (activeDirectory !== ".") {
      return activeDirectory.split("/").filter(Boolean);
    }
    return [];
  }, [selected, activeDirectory]);

  const collapsedSegments =
    breadcrumbSegments.length > 2 ? breadcrumbSegments.slice(0, -2) : [];
  const visibleSegments =
    breadcrumbSegments.length > 2 ? breadcrumbSegments.slice(-2) : breadcrumbSegments;

  function reload() {
    abortAllDirectories();
    setSleepingCycle(null);
    setDirectories({});
    for (const path of expanded) {
      if (path !== ".") loadDirectory(path, true);
    }
    setRefreshKey((key) => key + 1);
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
      if (!directories[path] || directories[path].error) {
        loadDirectory(path);
      }
    }
  }

  function openBreadcrumbDirectory(dirPath: string) {
    setActiveDirectory(dirPath);
    setSelected(null);
    if (mobile) setMobileView("tree");
    setExpanded((current) => {
      const next = new Set(current);
      next.add(dirPath);
      return next;
    });
    if (dirPath !== "." && (!directories[dirPath] || directories[dirPath].error)) {
      loadDirectory(dirPath);
    }
  }

  async function copyContent() {
    if (!preview?.content) return;
    try {
      await navigator.clipboard.writeText(preview.content);
      toast.add(
        preview.truncated
          ? {
              title: "Copied truncated preview",
              description: "Download the file for full contents.",
              type: "success",
            }
          : { title: "Copied file content", type: "success" },
      );
    } catch {
      toast.add({ title: "Could not copy content", type: "error" });
    }
  }

  async function copyPath() {
    if (!selected) return;
    const fullPath =
      rootPath !== undefined
        ? `${displayRoot === "/" ? "" : displayRoot}/${selected.path}`
        : selected.path;
    try {
      await navigator.clipboard.writeText(fullPath);
      toast.add({ title: "Copied file path", type: "success" });
    } catch {
      toast.add({ title: "Could not copy path", type: "error" });
    }
  }

  function downloadFile() {
    if (!selected) return;
    const params = new URLSearchParams({ path: selected.path, download: "true" });
    const anchor = document.createElement("a");
    anchor.href = `${sandboxPath}/content?${params}`;
    anchor.download = selected.name;
    anchor.click();
  }

  function openSearch() {
    setSidebarOpen(true);
    if (mobile) setMobileView("tree");
    setSearchOpen(true);
    window.setTimeout(() => searchInputRef.current?.focus(), 0);
  }

  function renderTree(path: string, depth = 0): React.ReactNode {
    const entries = (directories[path]?.entries ?? []).filter((entry) => {
      if (!normalizedFilter) return true;
      if (entry.type === "dir") return true;
      return entry.name.toLowerCase().includes(normalizedFilter) ||
        entry.path.toLowerCase().includes(normalizedFilter);
    });
    if (entries.length === 0) {
      return (
        <p className="px-3 py-2 text-xs text-muted-foreground">
          {normalizedFilter ? "No matching files." : "Empty folder."}
        </p>
      );
    }
    return (
      <ul className="flex flex-col">
        {entries.map((entry) => {
          const isDirectory = entry.type === "dir";
          const isExpanded = expanded.has(entry.path);
          const isSelected = selected?.path === entry.path;
          const isUnavailable = entry.type === "symlink";

          if (!isDirectory) {
            return (
              <li key={entry.path}>
                <button
                  type="button"
                  disabled={isUnavailable}
                  title={isUnavailable ? "Symbolic links cannot be opened" : entry.path}
                  aria-current={isSelected ? "true" : undefined}
                  onClick={() => {
                    setSelected(entry);
                    setActiveDirectory(path);
                    setMarkdownMode("preview");
                    if (mobile) setMobileView("viewer");
                  }}
                  className={cn(
                    "flex h-7 w-full min-w-0 items-center gap-1.5 px-2.5 text-left text-xs transition-colors hover:bg-muted/70 disabled:opacity-50",
                    isSelected && "bg-muted font-medium text-foreground",
                  )}
                >
                  <span className="size-3 shrink-0" aria-hidden="true" />
                  <FileIcon name={entry.name} />
                  <span className="min-w-0 flex-1 truncate">{entry.name}</span>
                  {isUnavailable ? (
                    <Badge variant="outline" className="shrink-0">Link</Badge>
                  ) : (
                    <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
                      {formatSize(entry.size)}
                    </span>
                  )}
                </button>
              </li>
            );
          }

          const dirState = directories[entry.path];
          return (
            <li key={entry.path}>
              <Collapsible
                open={isExpanded}
                onOpenChange={(open) => setFolderOpen(entry.path, open)}
              >
                <CollapsibleTrigger
                  style={
                    isExpanded
                      ? { top: depth * 28, zIndex: Math.max(1, 20 - depth) }
                      : undefined
                  }
                  className={cn(
                    "flex h-7 w-full min-w-0 items-center gap-1.5 px-2 text-left text-xs transition-colors hover:bg-muted/70",
                    isExpanded && "sticky border-b border-border/60 bg-background",
                    activeDirectory === entry.path && !selected && "bg-muted font-medium text-foreground",
                  )}
                >
                  <CaretRight
                    aria-hidden="true"
                    className={cn(
                      "size-3 shrink-0 text-muted-foreground transition-transform",
                      isExpanded && "rotate-90",
                    )}
                  />
                  <FolderIcon name={entry.name} open={isExpanded} />
                  <span className="min-w-0 flex-1 truncate">{entry.name}</span>
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <div className="ml-3 border-l pl-1">
                    {dirState?.error ? (
                      <div className="flex items-center justify-between gap-2 px-2 py-1.5 text-xs text-muted-foreground">
                        <span className="truncate">Unavailable</span>
                        <button
                          type="button"
                          className="shrink-0 underline hover:text-foreground"
                          onClick={() => loadDirectory(entry.path, true)}
                        >
                          Retry
                        </button>
                      </div>
                    ) : dirState?.loading && !dirState.entries.length ? (
                      <div className="px-2 py-1.5">
                        <TextSkeleton label="Loading folder" />
                      </div>
                    ) : (
                      renderTree(entry.path, depth + 1)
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

  const showingMobileViewer = mobile && mobileView === "viewer" && Boolean(selected);

  const viewerPane = (
    <div className="flex h-full min-h-0 flex-col overflow-hidden">
      {previewError ? (
        <Empty className="min-h-0 flex-1 border-0">
          <EmptyHeader>
            <EmptyTitle>Preview unavailable</EmptyTitle>
            <EmptyDescription>{previewError}</EmptyDescription>
          </EmptyHeader>
          <Button type="button" variant="outline" size="sm" onClick={reload}>
            Retry
          </Button>
        </Empty>
      ) : previewLoading ? (
        <div className="p-4">
          <TextSkeleton label="Loading file" />
        </div>
      ) : selected?.type === "file" && imageMimeForPath(selected.path) && resolvedSandbox ? (
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-4 overflow-auto p-6">
          <WorkspaceImage
            sandboxName={resolvedSandbox}
            path={selected.path}
            alt={selected.name}
            className="max-h-full max-w-full"
          />
          <Button type="button" variant="outline" size="sm" onClick={downloadFile}>
            <DownloadSimple data-icon="inline-start" aria-hidden="true" />
            Download
          </Button>
        </div>
      ) : preview?.isBinary ? (
        <Empty className="min-h-0 flex-1 border-0">
          <EmptyHeader>
            <EmptyTitle>Binary file</EmptyTitle>
            <EmptyDescription>{preview.mimeType}</EmptyDescription>
          </EmptyHeader>
          <Button type="button" variant="outline" size="sm" onClick={downloadFile}>
            <DownloadSimple data-icon="inline-start" aria-hidden="true" />
            Download
          </Button>
        </Empty>
      ) : preview ? (
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {preview.truncated && (
            <div className="shrink-0 border-b bg-muted/40 px-3 py-1.5 text-[11px] text-muted-foreground">
              Preview truncated. Download the file for full contents.
            </div>
          )}
          {isMarkdown && markdownMode === "preview" ? (
            <div className="min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden p-4">
              <MarkdownContent
                content={preview.content ?? ""}
                className="mx-0 max-w-none text-sm"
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
                  if (!target || !resolvedSandbox) {
                    return <span className="text-xs text-muted-foreground">{label}</span>;
                  }
                  return (
                    <WorkspaceImage
                      sandboxName={resolvedSandbox}
                      path={target}
                      alt={label}
                      width={imgProps?.width}
                      height={imgProps?.height}
                      onClick={() => {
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
                    />
                  );
                }}
              />
            </div>
          ) : (
            <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden py-2 font-mono text-xs leading-relaxed">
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
          )}
        </div>
      ) : (
        <Empty className="min-h-0 flex-1 border-0">
          <EmptyHeader>
            <EmptyTitle>No file selected</EmptyTitle>
            <EmptyDescription>
              Choose a file from the tree to inspect its contents.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      )}
    </div>
  );

  const treePane = (
    <div className={cn("flex h-full min-h-0 flex-col bg-background", !mobile && "border-l")}>
      <div className="flex h-9 shrink-0 items-center justify-between gap-1 border-b px-2">
        <button
          type="button"
          onClick={() => setRootExpanded((open) => !open)}
          aria-expanded={rootExpanded}
          className="flex min-w-0 flex-1 items-center gap-1.5 px-1 py-1 text-left text-xs font-medium text-foreground transition-colors hover:text-foreground/80"
        >
          {rootExpanded ? (
            <CaretDown className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
          ) : (
            <CaretRight className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
          )}
          <span className="truncate">{workspaceLabel === "workspace" ? "Workspace" : workspaceLabel}</span>
          {root?.truncated && (
            <span className="shrink-0 font-normal tabular-nums text-muted-foreground">1,000+</span>
          )}
        </button>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Refresh file tree"
          title="Refresh"
          onClick={reload}
        >
          <ArrowsClockwise aria-hidden="true" />
        </Button>
      </div>
      {searchOpen && (
        <div className="flex shrink-0 items-center gap-1 border-b px-2 py-1.5">
          <Input
            ref={searchInputRef}
            type="search"
            value={filterText}
            onChange={(event) => setFilterText(event.target.value)}
            placeholder="Filter files…"
            aria-label="Filter workspace files"
            className="h-7 text-xs"
          />
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Close file search"
            onClick={() => {
              setFilterText("");
              setSearchOpen(false);
            }}
          >
            <X aria-hidden="true" />
          </Button>
        </div>
      )}
      {rootExpanded && (
        <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden">
          {root?.error ? (
            <div className="flex flex-col items-start gap-2 p-3 text-xs text-muted-foreground">
              <span>{root.error}</span>
              <Button type="button" variant="outline" size="xs" onClick={reload}>
                Retry
              </Button>
            </div>
          ) : loadingRoot ? (
            <div className="p-3">
              <TextSkeleton label="Loading files" />
            </div>
          ) : (
            renderTree(".")
          )}
        </div>
      )}
    </div>
  );

  return (
    <div
      className={cn(
        "flex h-full min-h-0 w-full min-w-0 flex-col bg-background",
        !mobile && "border-l",
      )}
      aria-label="Workspace file explorer"
    >
      <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b px-3">
        {showingMobileViewer && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Back to file tree"
            title="Back to files"
            className="shrink-0"
            onClick={() => setMobileView("tree")}
          >
            <ArrowLeft aria-hidden="true" />
          </Button>
        )}
        <Breadcrumb className="min-w-0 flex-1 overflow-hidden">
          <BreadcrumbList className="flex-nowrap overflow-hidden text-xs">
            <BreadcrumbItem className="min-w-0">
              {breadcrumbSegments.length ? (
                <BreadcrumbLink
                  render={
                    <button
                      type="button"
                      onClick={() => openBreadcrumbDirectory(".")}
                    />
                  }
                  className="max-w-32 truncate font-mono"
                >
                  {workspaceLabel}
                </BreadcrumbLink>
              ) : (
                <BreadcrumbPage className="max-w-32 truncate font-mono">
                  {workspaceLabel}
                </BreadcrumbPage>
              )}
            </BreadcrumbItem>
            {collapsedSegments.length > 0 && (
              <>
                <BreadcrumbSeparator className="shrink-0" />
                <BreadcrumbItem className="shrink-0">
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      aria-label="Show parent folders"
                      className="flex items-center rounded-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
                    >
                      <BreadcrumbEllipsis className="size-4" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="start">
                      {collapsedSegments.map((segment, index) => {
                        const segPath = breadcrumbSegments.slice(0, index + 1).join("/");
                        return (
                          <DropdownMenuItem
                            key={segPath}
                            onClick={() => openBreadcrumbDirectory(segPath)}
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
              const isLast = absoluteIndex === breadcrumbSegments.length - 1;
              const segPath = breadcrumbSegments.slice(0, absoluteIndex + 1).join("/");
              const isFileSegment = isLast && selected?.type === "file";
              return (
                <Fragment key={segPath}>
                  <BreadcrumbSeparator className="shrink-0" />
                  <BreadcrumbItem className={isLast ? "shrink-0" : "min-w-0"}>
                    {isLast ? (
                      <BreadcrumbPage className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap font-mono">
                        {isFileSegment && <FileIcon name={segment} className="size-3.5" />}
                        <span>{segment}</span>
                      </BreadcrumbPage>
                    ) : (
                      <BreadcrumbLink
                        render={
                          <button
                            type="button"
                            onClick={() =>
                              !isFileSegment && openBreadcrumbDirectory(segPath)
                            }
                          />
                        }
                        className="max-w-32 truncate font-mono"
                      >
                        {segment}
                      </BreadcrumbLink>
                    )}
                  </BreadcrumbItem>
                </Fragment>
              );
            })}
          </BreadcrumbList>
        </Breadcrumb>

        <div className="flex shrink-0 items-center gap-1">
          {isMarkdown && preview && !preview.isBinary && (
            <div
              role="group"
              aria-label="Markdown view mode"
              className="mr-1 inline-flex shrink-0 items-center border p-0.5 text-[11px]"
            >
              <button
                type="button"
                aria-pressed={markdownMode === "preview"}
                onClick={() => setMarkdownMode("preview")}
                className={cn(
                  "px-2 py-0.5 transition-colors",
                  markdownMode === "preview"
                    ? "bg-muted font-medium text-foreground"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                Preview
              </button>
              <button
                type="button"
                aria-pressed={markdownMode === "raw"}
                onClick={() => setMarkdownMode("raw")}
                className={cn(
                  "px-2 py-0.5 transition-colors",
                  markdownMode === "raw"
                    ? "bg-muted font-medium text-foreground"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                Raw
              </button>
            </div>
          )}
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="File actions"
                />
              }
            >
              <DotsThree weight="bold" aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                disabled={!preview?.content}
                onClick={() => void copyContent()}
              >
                <Copy aria-hidden="true" />
                Copy content
              </DropdownMenuItem>
              <DropdownMenuItem
                disabled={!selected || selected.type !== "file"}
                onClick={downloadFile}
              >
                <DownloadSimple aria-hidden="true" />
                Download file
              </DropdownMenuItem>
              <DropdownMenuItem
                disabled={!selected}
                onClick={() => void copyPath()}
              >
                <Copy aria-hidden="true" />
                Copy path
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={openSearch}>
                <MagnifyingGlass aria-hidden="true" />
                Search
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Reload workspace files"
            title="Reload"
            onClick={reload}
          >
            <ArrowsClockwise aria-hidden="true" />
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={
              mobile
                ? showingMobileViewer
                  ? "Show file tree"
                  : "Show file viewer"
                : sidebarOpen
                  ? "Hide file tree"
                  : "Show file tree"
            }
            title={
              mobile
                ? showingMobileViewer
                  ? "Show file tree"
                  : "Show file viewer"
                : sidebarOpen
                  ? "Hide file tree"
                  : "Show file tree"
            }
            aria-pressed={mobile ? !showingMobileViewer : sidebarOpen}
            disabled={mobile && !selected}
            onClick={() => {
              if (mobile) {
                setMobileView((view) => (view === "tree" ? "viewer" : "tree"));
              } else {
                setSidebarOpen((open) => !open);
              }
            }}
          >
            <SidebarSimple aria-hidden="true" />
          </Button>
          {onClose && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="Close workspace explorer"
              title="Close"
              onClick={onClose}
            >
              <X aria-hidden="true" />
            </Button>
          )}
        </div>
      </div>

      {sleeping ? (
        <Empty className="min-h-0 flex-1 border-0">
          <EmptyHeader>
            <EmptyTitle>Sandbox is sleeping</EmptyTitle>
            <EmptyDescription>
              Sandbox is sleeping. Send a message or wake it to browse files.
            </EmptyDescription>
          </EmptyHeader>
          {resolvedSandbox && (
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              Retry
            </Button>
          )}
        </Empty>
      ) : mobile ? (
        <div className="min-h-0 flex-1 overflow-hidden">
          {showingMobileViewer ? viewerPane : treePane}
        </div>
      ) : (
        <ResizablePanelGroup orientation="horizontal" className="min-h-0 flex-1">
          <ResizablePanel defaultSize={sidebarOpen ? "66%" : "100%"} minSize="30%">
            {viewerPane}
          </ResizablePanel>

          {sidebarOpen && (
            <>
              <ResizableHandle />
              <ResizablePanel defaultSize="34%" minSize="18%" maxSize="60%">
                {treePane}
              </ResizablePanel>
            </>
          )}
        </ResizablePanelGroup>
      )}
    </div>
  );
}
