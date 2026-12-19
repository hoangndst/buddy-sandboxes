"use client";
import { CaretRightIcon, FileIcon, FolderIcon } from "@phosphor-icons/react";
import {
  Collapsible,
  CollapsibleTrigger,
  CollapsibleContent,
} from "@/components/ui/collapsible";
import { TraceLine, TraceIcon, TraceTitle } from "@/components/ui/trace";
import { Button } from "@/components/ui/button";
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
    <CodeBlock size="sm">
      <CodeBlockContent wrap className="max-h-56 text-[11px] leading-relaxed">
        {diff.split("\n").map((line, i) => {
          const added = line.startsWith("+") && !line.startsWith("+++");
          const removed = line.startsWith("-") && !line.startsWith("---");
          return (
            <div
              key={i}
              className={cn(
                "px-1.5 -mx-1.5",
                added && "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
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
  const op = node.file?.operation;
  if (node.file && !node.file.diff)
    return (
      <TraceLine>
        <TraceIcon>
          <FileIcon />
        </TraceIcon>
        <TraceTitle className="min-w-0 flex-1 truncate">{node.name}</TraceTitle>
        {op && opLabel[op] && (
          <span className={cn("shrink-0 font-mono text-[11px]", opTone[op])}>
            {opLabel[op]}
          </span>
        )}
      </TraceLine>
    );
  return (
    <Collapsible defaultOpen={!node.file}>
      <CollapsibleTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="h-7 w-full justify-start gap-1.5 px-1.5 text-xs font-normal"
          />
        }
      >
        <CaretRightIcon data-icon="inline-start" className="size-3 shrink-0" />
        {node.file ? (
          <FileIcon className="size-3.5 shrink-0 text-muted-foreground" />
        ) : (
          <FolderIcon className="size-3.5 shrink-0 text-muted-foreground" />
        )}
        <span className="min-w-0 flex-1 truncate text-left">{node.name}</span>
        {op && opLabel[op] && (
          <span className={cn("shrink-0 font-mono text-[11px]", opTone[op])}>
            {opLabel[op]}
          </span>
        )}
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div className="ms-4 flex min-w-0 flex-col gap-1 pt-1">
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
  return (
    <div role="group" aria-label="Changed files">
      {fileTree(files).map((node) => (
        <Node key={node.path} node={node} />
      ))}
    </div>
  );
}
