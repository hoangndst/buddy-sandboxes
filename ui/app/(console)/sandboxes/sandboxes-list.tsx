"use client";

import { useMemo, useState } from "react";
import { useStatusState } from "@/hooks/use-query-state";
import { sandboxStatuses } from "@/lib/query-state";
import Link from "next/link";
import {
  ArrowSquareOut,
  Copy,
  Cube,
  DotsThree,
  MagnifyingGlass,
  Plus,
  TerminalWindow,
} from "@phosphor-icons/react";
import { LocalTime } from "@/components/local-time";
import { shortSandboxImage } from "@/lib/sandbox-image";
import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyMedia,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { toast } from "@/components/ui/toast";
import { WakeSandbox } from "@/components/wake-sandbox";
import { sandboxDisplayStatus, sandboxIsSleeping } from "@/lib/sandbox-status";

export type SandboxListItem = {
  suspensionPhase?: string;
  name: string;
  phase?: string;
  image?: string;
  namespace?: string;
  createdAt?: string;
  credentialId?: string | null;
  credentialName?: string | null;
  credentialService?: string | null;
};

type PhaseFilter = (typeof sandboxStatuses)[number];

function formatSandboxCredential(sandbox: SandboxListItem) {
  if (sandbox.credentialName) {
    return sandbox.credentialService
      ? `${sandbox.credentialName} (${sandbox.credentialService})`
      : sandbox.credentialName;
  }
  if (sandbox.credentialId) return sandbox.credentialId;
  return "-";
}

function CreatedDate({ value }: { value?: string }) {
  return <LocalTime value={value} variant="date" />;
}

function shortImage(image?: string) {
  if (!image) return "-";
  return shortSandboxImage(image);
}

function classifyPhase(sandbox: SandboxListItem): Exclude<PhaseFilter, "all"> | "other" {
  const status = sandboxDisplayStatus(sandbox).toLowerCase();
  if (status === "running") return "running";
  if (status === "sleeping" || status === "suspended" || status === "hibernating") return "sleeping";
  if (status === "failed" || status === "error") return "failed";
  return "other";
}

function SandboxRowActions({ sandbox }: { sandbox: SandboxListItem }) {
  const encoded = encodeURIComponent(sandbox.name);
  async function copyName() {
    try {
      await navigator.clipboard.writeText(sandbox.name);
      toast.add({ title: "Copied sandbox name", type: "success" });
    } catch {
      toast.add({ title: "Could not copy sandbox name", type: "error" });
    }
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={`Actions for ${sandbox.name}`}
          />
        }
      >
        <DotsThree weight="bold" aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuGroup>
          <DropdownMenuItem render={<Link prefetch={false} href={`/sandboxes/${encoded}`} />}>
            <ArrowSquareOut aria-hidden="true" />
            View details
          </DropdownMenuItem>
          <DropdownMenuItem render={<Link prefetch={false} href={`/sandboxes/${encoded}/terminal`} />}>
            <TerminalWindow aria-hidden="true" />
            Open terminal
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => void copyName()}>
            <Copy aria-hidden="true" />
            Copy name
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function SandboxesList({ items }: { items: SandboxListItem[] }) {
  const [query, setQuery] = useState("");
  const [phase, setPhase] = useStatusState(sandboxStatuses, "all");
  const [imageFilter, setImageFilter] = useState<string>("all");

  const counts = useMemo(() => {
    let running = 0;
    let sleeping = 0;
    let failed = 0;
    for (const item of items) {
      const kind = classifyPhase(item);
      if (kind === "running") running += 1;
      else if (kind === "sleeping") sleeping += 1;
      else if (kind === "failed") failed += 1;
    }
    return { all: items.length, running, sleeping, failed };
  }, [items]);

  const images = useMemo(() => {
    const unique = new Set<string>();
    for (const item of items) {
      if (item.image) unique.add(shortImage(item.image));
    }
    return Array.from(unique).sort();
  }, [items]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return items.filter((item) => {
      if (phase !== "all" && classifyPhase(item) !== phase) return false;
      if (imageFilter !== "all" && shortImage(item.image) !== imageFilter) return false;
      if (!q) return true;
      const haystack = `${item.name} ${item.image ?? ""} ${item.namespace ?? ""} ${formatSandboxCredential(item)}`.toLowerCase();
      return haystack.includes(q);
    });
  }, [items, phase, imageFilter, query]);

  if (!items.length) {
    return (
      <Card>
        <CardContent>
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon"><Cube aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>Create your first sandbox</EmptyTitle>
              <EmptyDescription>Choose an image to get started.</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button nativeButton={false} variant="outline" render={<Link href="/sandboxes/new" />}>
                <Plus data-icon="inline-start" aria-hidden="true" />
                Create sandbox
              </Button>
            </EmptyContent>
          </Empty>
        </CardContent>
      </Card>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
        <div className="flex min-w-0 flex-1 flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center">
          <InputGroup className="w-full sm:max-w-xs">
            <InputGroupAddon>
              <MagnifyingGlass aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              type="search"
              placeholder="Search sandboxes"
              aria-label="Search sandboxes"
            />
          </InputGroup>

          <div className="overflow-x-auto no-scrollbar">
            <ToggleGroup
              aria-label="Filter by phase"
              variant="outline"
              spacing={0}
              value={[phase]}
              onValueChange={(values) => {
                const next = values[0];
                if (sandboxStatuses.some((status) => status === next)) setPhase(next as PhaseFilter);
              }}
            >
              <ToggleGroupItem value="all">
                All <span className="font-mono text-muted-foreground tabular-nums">{counts.all}</span>
              </ToggleGroupItem>
              <ToggleGroupItem value="running">
                Running <span className="font-mono text-muted-foreground tabular-nums">{counts.running}</span>
              </ToggleGroupItem>
              <ToggleGroupItem value="sleeping">
                Sleeping <span className="font-mono text-muted-foreground tabular-nums">{counts.sleeping}</span>
              </ToggleGroupItem>
              <ToggleGroupItem value="failed">
                Failed <span className="font-mono text-muted-foreground tabular-nums">{counts.failed}</span>
              </ToggleGroupItem>
            </ToggleGroup>
          </div>
        </div>

        {images.length > 1 && (
          <Select value={imageFilter} onValueChange={(value) => setImageFilter(value ?? "all")}>
            <SelectTrigger aria-label="Filter by image" className="w-full sm:w-48">
              <SelectValue>
                {imageFilter === "all" ? "All images" : imageFilter}
              </SelectValue>
            </SelectTrigger>
            <SelectContent align="end">
              <SelectGroup>
                <SelectItem value="all">All images</SelectItem>
                {images.map((image) => (
                  <SelectItem key={image} value={image}>
                    {image}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        )}
      </div>

      {filtered.length === 0 ? (
        <Card>
          <CardContent>
            <Empty>
              <EmptyHeader>
                <EmptyTitle>No matching sandboxes</EmptyTitle>
                <EmptyDescription>
                  Try clearing your search or phase filter.
                </EmptyDescription>
              </EmptyHeader>
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setQuery("");
                  setPhase("all");
                  setImageFilter("all");
                }}
              >
                Clear filters
              </Button>
            </Empty>
          </CardContent>
        </Card>
      ) : (
        <>
          <Card className="hidden gap-0 pt-0 md:flex">
            <CardContent className="overflow-x-auto p-0">
              <Table className="table-fixed">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-full min-w-0">Sandbox</TableHead>
                    <TableHead className="hidden w-44 lg:table-cell">Image</TableHead>
                    <TableHead className="hidden w-32 xl:table-cell">Credential</TableHead>
                    <TableHead className="w-32 whitespace-nowrap">Status</TableHead>
                    <TableHead className="hidden w-28 whitespace-nowrap text-right lg:table-cell">Created</TableHead>
                    <TableHead className="w-40 whitespace-nowrap text-right"><span className="sr-only">Actions</span></TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filtered.map((item) => {
                    const encoded = encodeURIComponent(item.name);
                    const status = sandboxDisplayStatus(item);
                    const isRunning = status.toLowerCase() === "running";
                    const isSleeping = sandboxIsSleeping(item);
                    return (
                      <TableRow key={item.name}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link prefetch={false}
                            className="block wrap-anywhere font-mono font-medium hover:text-primary hover:underline"
                            href={`/sandboxes/${encoded}`}
                            title={item.name}
                          >
                            {item.name}
                          </Link>
                          {item.namespace && (
                            <span
                              className="block truncate font-mono text-xs text-muted-foreground"
                              title={item.namespace}
                            >
                              {item.namespace}
                            </span>
                          )}
                        </TableCell>
                        <TableCell
                          className="hidden truncate font-mono text-muted-foreground lg:table-cell"
                          title={item.image || undefined}
                        >
                          {shortImage(item.image)}
                        </TableCell>
                        <TableCell
                          className="hidden truncate text-muted-foreground xl:table-cell"
                          title={formatSandboxCredential(item)}
                        >
                          {formatSandboxCredential(item)}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <StatusBadge status={status} />
                        </TableCell>
                        <TableCell
                          className="hidden whitespace-nowrap text-right font-mono text-muted-foreground lg:table-cell"
                          title={item.createdAt ? new Date(item.createdAt).toISOString() : undefined}
                        >
                          <CreatedDate value={item.createdAt} />
                        </TableCell>
                        <TableCell className="whitespace-nowrap text-right">
                          <div className="inline-flex items-center justify-end gap-1">
                            {isRunning ? (
                              <Button
                                nativeButton={false}
                                variant="outline"
                                size="sm"
                                render={<Link prefetch={false} href={`/sandboxes/${encoded}/terminal`} />}
                              >
                                <TerminalWindow data-icon="inline-start" aria-hidden="true" />
                                Terminal
                              </Button>
                            ) : isSleeping ? (
                              <WakeSandbox name={item.name} />
                            ) : (
                              <Button
                                nativeButton={false}
                                variant="outline"
                                size="sm"
                                render={<Link prefetch={false} href={`/sandboxes/${encoded}`} />}
                              >
                                Details
                              </Button>
                            )}
                            <SandboxRowActions sandbox={item} />
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </CardContent>
            <CardFooter className="justify-between text-xs text-muted-foreground border-t [.border-t]:pt-3 pb-3">
              <span>
                Showing {filtered.length} of {items.length}{" "}
                {items.length === 1 ? "sandbox" : "sandboxes"}
              </span>
            </CardFooter>
          </Card>

          <div data-stagger className="flex flex-col gap-3 md:hidden">
            {filtered.map((item) => {
              const encoded = encodeURIComponent(item.name);
              const status = sandboxDisplayStatus(item);
              return (
                <Card key={item.name} size="sm">
                  <CardHeader>
                    <CardTitle className="min-w-0">
                      <Link prefetch={false}
                        className="block wrap-anywhere font-mono hover:text-primary hover:underline"
                        href={`/sandboxes/${encoded}`}
                        title={item.name}
                      >
                        {item.name}
                      </Link>
                    </CardTitle>
                    <CardDescription className="flex items-center gap-2 pt-1">
                      <StatusBadge status={status} />
                    </CardDescription>
                    <CardAction>
                      <SandboxRowActions sandbox={item} />
                    </CardAction>
                  </CardHeader>
                  <Separator />
                  <CardContent className="flex items-center justify-between gap-3 font-mono text-muted-foreground">
                    <span className="min-w-0 truncate" title={item.image || undefined}>
                      {shortImage(item.image)}
                    </span>
                    <span className="shrink-0">
                      <CreatedDate value={item.createdAt} />
                    </span>
                  </CardContent>
                </Card>
              );
            })}
          </div>
        </>
      )}
    </div>
  );
}
