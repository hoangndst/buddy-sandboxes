"use client";
import { useState } from "react";
import {
  CaretRightIcon,
  FileIcon,
  FolderIcon,
  FolderOpenIcon,
} from "@phosphor-icons/react";
import {
  Collapsible,
  CollapsibleTrigger,
  CollapsibleContent,
} from "@/components/ui/collapsible";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { fileTree, type FileChange, type FileNode } from "@/lib/ai-elements";
import { cn } from "@/lib/utils";

const opTone: Record<string, string> = {
  create: "text-emerald-600 dark:text-emerald-400",
  edit: "text-amber-600 dark:text-amber-400",
  delete: "text-destructive",
  move: "text-muted-foreground",
};
const opLabel: Record<string, string> = {
  create: "A",
  edit: "M",
  delete: "D",
  move: "R",
};

function DiffText({ diff }: { diff: string }) {
  return (
    <CodeBlock size="sm" className="my-1">
      <CodeBlockContent wrap className="max-h-56 text-[11px] leading-relaxed">
        {diff.split("\n").map((line, i) => {
          const added = line.startsWith("+") && !line.startsWith("+++");
          const removed = line.startsWith("-") && !line.startsWith("---");
          return (
            <div
              key={i}
              className={cn(
                "-mx-1.5 px-1.5",
                added &&
                  "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
                removed && "bg-destructive/10 text-destructive",
              )}
            >
              {line || " "}
            </div>
          );
        })}
      </CodeBlockContent>
    </CodeBlock>
  );
}

function Node({ node }: { node: FileNode }) {
  const isFolder = !node.file;
  const [open, setOpen] = useState(isFolder);
  const op = node.file?.operation;

  if (node.file && !node.file.diff) {
    return (
      <div className="flex h-6 min-w-0 items-center gap-1.5 rounded-sm px-1.5 text-xs">
        <span className="size-3 shrink-0" />
        <FileIcon className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="min-w-0 flex-1 truncate">{node.name}</span>
        {op && opLabel[op] && (
          <span className={cn("shrink-0 font-mono text-[10px]", opTone[op])}>
            {opLabel[op]}
          </span>
        )}
      </div>
    );
  }

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger className="flex h-6 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-sm px-1.5 text-left text-xs transition-colors hover:bg-muted/60">
        <CaretRightIcon
          className={cn(
            "size-3 shrink-0 text-muted-foreground transition-transform",
            open && "rotate-90",
          )}
        />
        {isFolder ? (
          open ? (
            <FolderOpenIcon className="size-3.5 shrink-0 text-muted-foreground" />
          ) : (
            <FolderIcon className="size-3.5 shrink-0 text-muted-foreground" />
          )
        ) : (
          <FileIcon className="size-3.5 shrink-0 text-muted-foreground" />
        )}
        <span className="min-w-0 flex-1 truncate font-mono text-[11px]">
          {node.name}
        </span>
        {op && opLabel[op] && (
          <span className={cn("shrink-0 font-mono text-[10px]", opTone[op])}>
            {opLabel[op]}
          </span>
        )}
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div
          className={cn(
            "min-w-0",
            isFolder ? "ms-3 border-l border-border/60 pl-1.5" : "ms-4",
          )}
        >
          {node.children.map((child) => (
            <Node key={child.path} node={child} />
          ))}
          {node.file?.diff && <DiffText diff={node.file.diff} />}
        </div>
      </CollapsibleContent>
    </Collapsible>
  );
}

export function FileTree({ files }: { files: FileChange[] }) {
  const nodes = fileTree(files);
  if (!nodes.length) return null;
  return (
    <div
      role="group"
      aria-label="Changed files"
      className="my-1 rounded-md border border-border/70 bg-muted/20 p-1.5"
    >
      {nodes.map((node) => (
        <Node key={node.path} node={node} />
      ))}
    </div>
  );
}
