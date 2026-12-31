"use client";

import { useState } from "react";
import { queryHref } from "@/lib/query-state";
import { Input } from "@/components/ui/input";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { useRouter } from "next/navigation";
import { AgentsConsole } from "@/app/(console)/agents/agents-console";
import { TasksConsole } from "@/app/(console)/tasks/tasks-console";
import { StatusBadge } from "@/components/status-badge";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { CubeIcon, FolderSimpleIcon } from "@phosphor-icons/react";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Button } from "@/components/ui/button";
import { LoadError } from "@/components/load-error";
import { formatRelativeTime } from "@/lib/relative-time";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

export type Sandbox = {
  name: string;
  image?: string;
  phase?: string;
  suspensionPhase?: string;
  suspend?: boolean;
  createdAt?: string;
};

export function Resources({
  tab,
  namespace,
  choices,
  sandboxes,
  userFilter = "",
  limit = "25",
}: {
  tab: "tasks" | "agents" | "sandboxes";
  namespace: string;
  choices: { value: string; label: string }[];
  sandboxes: Sandbox[] | null;
  userFilter?: string;
  limit?: string;
}) {
  const router = useRouter();
  const [user, setUser] = useState(userFilter);
  const [pageLimit, setPageLimit] = useState(limit);
  const options =
    tab === "sandboxes"
      ? choices
      : [{ value: "*", label: "All namespaces" }, ...choices];
  function navigate(
    next: string,
    scope: string,
    creator = userFilter,
    count = limit,
  ) {
    const { pathname, search, hash } = window.location;
    router.push(queryHref(pathname, search, hash, {
      tab: next === "sandboxes" ? null : next,
      namespace: scope && scope !== "*" ? scope : null,
      user: creator || null,
      limit: count === "25" ? null : count,
    }));
  }
  return (
    <Tabs
      value={tab}
      onValueChange={(value) => { if (value === "sandboxes" || value === "agents" || value === "tasks") navigate(value, namespace); }}
      className="min-w-0 gap-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <TabsList variant="page" aria-label="Resource type">
          <TabsTrigger value="sandboxes">Sandboxes</TabsTrigger>
          <TabsTrigger value="agents">Agents</TabsTrigger>
          <TabsTrigger value="tasks">Tasks</TabsTrigger>
        </TabsList>
        {options.length > 0 && (
          <Select
            value={namespace || "*"}
            items={options}
            onValueChange={(value) => {
              if (value) navigate(tab, value);
            }}
          >
            <SelectTrigger aria-label="Namespace" className="w-full sm:w-60">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {options.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    <span className="flex min-w-0 flex-col">
                      <span>{item.label}</span>
                      {item.label !== item.value && (
                        <span className="text-muted-foreground">
                          {item.value}
                        </span>
                      )}
                    </span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        )}
      </div>
      {tab !== "sandboxes" && (
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            navigate(tab, namespace, user.trim(), pageLimit);
          }}
        >
          <FieldGroup className="flex-row flex-wrap">
            <Field className="w-full sm:w-64">
              <FieldLabel htmlFor="resource-user">Creator user ID</FieldLabel>
              <Input
                id="resource-user"
                placeholder="All users"
                value={user}
                onChange={(e) => setUser(e.target.value)}
              />
            </Field>
            <Field className="w-28">
              <FieldLabel htmlFor="resource-limit">Page size</FieldLabel>
              <Input
                id="resource-limit"
                type="number"
                min={1}
                max={99}
                required
                value={pageLimit}
                onChange={(e) => setPageLimit(e.target.value)}
              />
            </Field>
          </FieldGroup>
          <Button type="submit" variant="outline">
            Apply filters
          </Button>
        </form>
      )}
      <TabsContent value="sandboxes" className="min-w-0">
        {!namespace ? (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon"><FolderSimpleIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No namespaces available</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : !sandboxes ? (
          <LoadError title="Could not load sandboxes" onRetry={() => router.refresh()} />
        ) : sandboxes.length ? (
          <div className="min-w-0 overflow-x-auto rounded-lg border">
            <Table aria-label="Sandboxes" className="table-fixed">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-full min-w-0">Name</TableHead>
                  <TableHead className="hidden w-56 lg:table-cell">Image</TableHead>
                  <TableHead className="w-32">Status</TableHead>
                  <TableHead className="hidden w-24 md:table-cell">Created</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {sandboxes.map((item) => (
                  <TableRow key={item.name}>
                    <TableCell className="min-w-0 truncate font-medium" title={item.name}>{item.name}</TableCell>
                    <TableCell className="hidden truncate text-muted-foreground lg:table-cell" title={item.image || undefined}>
                      {item.image ? item.image.split("/").pop() || item.image : "-"}
                    </TableCell>
                    <TableCell>
                      <StatusBadge status={sandboxDisplayStatus(item)} />
                    </TableCell>
                    <TableCell className="hidden whitespace-nowrap text-muted-foreground md:table-cell" title={item.createdAt ? new Date(item.createdAt).toLocaleString() : undefined}>
                      {item.createdAt ? formatRelativeTime(item.createdAt) : "-"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon"><CubeIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No sandboxes in this namespace</EmptyTitle>
            </EmptyHeader>
          </Empty>
        )}
      </TabsContent>
      <TabsContent value="agents" className="min-w-0">
        {tab === "agents" && (
          <AgentsConsole
            key={`${namespace}:${userFilter}:${limit}`}
            namespace={namespace}
            userFilter={userFilter}
            limit={limit}
            platform
          />
        )}
      </TabsContent>
      <TabsContent value="tasks" className="min-w-0">
        {tab === "tasks" && (
          <TasksConsole
            key={`${namespace}:${userFilter}:${limit}`}
            namespace={namespace}
            userFilter={userFilter}
            limit={limit}
            platform
          />
        )}
      </TabsContent>
    </Tabs>
  );
}
