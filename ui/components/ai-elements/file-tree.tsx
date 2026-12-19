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
function Node({ node }: { node: FileNode }) {
  if (node.file && !node.file.diff)
    return (
      <TraceLine>
        <TraceIcon>
          <FileIcon />
        </TraceIcon>
        <TraceTitle>{node.name}</TraceTitle>
      </TraceLine>
    );
  return (
    <Collapsible defaultOpen={!node.file}>
      <CollapsibleTrigger
        render={
          <Button variant="ghost" size="sm" className="w-full justify-start" />
        }
      >
        <CaretRightIcon data-icon="inline-start" />
        {node.file ? <FileIcon /> : <FolderIcon />}
        {node.name}
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div className="ms-4 flex min-w-0 flex-col gap-1">
          {node.children.map((child) => (
            <Node key={child.path} node={child} />
          ))}
          {node.file?.diff && (
            <CodeBlock size="sm">
              <CodeBlockContent wrap className="max-h-64">
                {node.file.diff}
              </CodeBlockContent>
            </CodeBlock>
          )}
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
