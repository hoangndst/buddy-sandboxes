import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { StatusBadge } from "@/components/status-badge";
export const instant = false;

import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { SandboxDetail } from "@/app/(console)/sandboxes/[name]/sandbox-detail";
import { SandboxSessions } from "@/app/(console)/sandboxes/[name]/sandbox-sessions";
import { SandboxFiles } from "@/app/(console)/sandboxes/[name]/sandbox-files";
import { gatewayGet } from "@/lib/gateway";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { SandboxBreadcrumb } from "@/app/(console)/sandboxes/[name]/sandbox-breadcrumb";

type Workspace = {
  ephemeral: boolean;
  mountPath?: string;
  git?: { url: string; revision?: string; depth?: number; subpath?: string };
  persistentVolumeClaim?: { claimName: string; readOnly?: boolean };
};
type EffectiveWorkspace = { mountPath: string; readOnly?: boolean };
type Network = {
  allowAPIBroker?: boolean;
  allowInternetWeb: boolean;
  allowDNS: boolean;
  blockClusterInternal: boolean;
  blockMetadataService: boolean;
  allowedDomains?: string[];
};
type Sandbox = {
  name: string;
  namespace?: string;
  phase?: string;
  image?: string;
  createdAt?: string;
  startTime?: string;
  completionTime?: string;
  credentialId?: string | null;
  credentialName?: string | null;
  credentialService?: string | null;
  workspace?: Workspace;
  workspaceRef?: string;
  effectiveWorkspace?: EffectiveWorkspace;
  labels?: Record<string, string>;
  runtimeClassName?: string | null;
  shareProcessNamespace?: boolean;
  suspend?: boolean;
  suspensionPhase?: string;
  podName?: string;
  podIP?: string;
  failureReason?: string;
  failureMessage?: string;
  network?: Network;
  mcpServers?: Array<{ name: string; image: string; port?: number }>;
};

export async function generateMetadata({
  params,
}: PageProps<"/sandboxes/[name]">) {
  const { name } = await params;
  return { title: name };
}

export default async function SandboxPage({
  params,
}: PageProps<"/sandboxes/[name]">) {
  await connection();
  const { name } = await params;
  const sandbox = await gatewayGet<Sandbox>(
    `sandboxes/${encodeURIComponent(name)}`,
  );
  if (!sandbox) redirect("/login");
  if (!sandbox.name) notFound();
  const running = sandbox.phase?.toLowerCase() === "running";
  const readOnly =
    sandbox.effectiveWorkspace?.readOnly ??
    Boolean(sandbox.workspace?.persistentVolumeClaim?.readOnly);
  const workspaceMountPath =
    sandbox.effectiveWorkspace?.mountPath ??
    sandbox.workspace?.mountPath ??
    "/workspace";
  const canSuspend = sandbox.workspaceRef
    ? !readOnly
    : sandbox.workspace?.persistentVolumeClaim?.claimName
      ? !readOnly
      : Boolean(sandbox.workspace && !sandbox.workspace.ephemeral);
  const credentialLabel = sandbox.credentialName
    ? sandbox.credentialService
      ? `${sandbox.credentialName} (${sandbox.credentialService})`
      : sandbox.credentialName
    : (sandbox.credentialId ?? undefined);
  const details = (
    <Card>
      <CardHeader>
        <CardTitle>Environment details</CardTitle>
      </CardHeader>
      <CardContent>
        <Table>
          <TableBody>
            {[
              ["Container image", sandbox.image],
              ["Namespace", sandbox.namespace ?? "default"],
              ["Provider credential", credentialLabel],
              [
                "Created",
                sandbox.createdAt
                  ? new Date(sandbox.createdAt).toLocaleString()
                  : undefined,
              ],
              [
                "Started",
                sandbox.startTime
                  ? new Date(sandbox.startTime).toLocaleString()
                  : undefined,
              ],
              ["Pod", sandbox.podName],
              ["Pod address", sandbox.podIP],
              ["Failure reason", sandbox.failureReason],
              ["Failure details", sandbox.failureMessage],
            ]
              .filter((entry): entry is [string, string] => Boolean(entry[1]))
              .map(([label, value]) => (
                <TableRow key={label}>
                  <TableCell className="w-48 text-muted-foreground">
                    {label}
                  </TableCell>
                  <TableCell className="break-all">{value}</TableCell>
                </TableRow>
              ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
  const configuration = (
    <div className="grid gap-6">
      <Card>
        <CardHeader>
          <CardTitle>Workspace</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableBody>
              {[
                [
                  "Storage",
                  sandbox.workspaceRef
                    ? "Referenced persistent workspace"
                    : sandbox.workspace
                      ? sandbox.workspace.ephemeral
                        ? "Ephemeral"
                        : "Persistent"
                      : "Default",
                ],
                ["Workspace reference", sandbox.workspaceRef],
                [
                  "Mount path",
                  sandbox.effectiveWorkspace?.mountPath ??
                    sandbox.workspace?.mountPath,
                ],
                ["Access", readOnly ? "Read only" : undefined],
                ["Repository", sandbox.workspace?.git?.url],
                ["Revision", sandbox.workspace?.git?.revision],
                ["Repository subpath", sandbox.workspace?.git?.subpath],
                [
                  "Volume claim",
                  sandbox.workspace?.persistentVolumeClaim
                    ? `${sandbox.workspace.persistentVolumeClaim.claimName}${sandbox.workspace.persistentVolumeClaim.readOnly ? " (read only)" : ""}`
                    : undefined,
                ],
              ]
                .filter((entry): entry is [string, string] => Boolean(entry[1]))
                .map(([label, value]) => (
                  <TableRow key={label}>
                    <TableCell className="w-48 text-muted-foreground">
                      {label}
                    </TableCell>
                    <TableCell className="break-all">{value}</TableCell>
                  </TableRow>
                ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Runtime and network</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableBody>
              {[
                ["Runtime class", sandbox.runtimeClassName ?? "Default"],
                [
                  "Process namespace",
                  sandbox.shareProcessNamespace ? "Shared" : "Isolated",
                ],
                [
                  "Suspension",
                  sandbox.suspensionPhase ??
                    (sandbox.suspend ? "Suspended" : "Active"),
                ],
                ...(sandbox.network
                  ? [
                      [
                        "Web access",
                        sandbox.network.allowInternetWeb
                          ? "Allowed"
                          : "Blocked",
                      ],
                      ["DNS", sandbox.network.allowDNS ? "Allowed" : "Blocked"],
                      [
                        "Cluster internal access",
                        sandbox.network.blockClusterInternal
                          ? "Blocked"
                          : "Allowed",
                      ],
                      [
                        "Metadata service",
                        sandbox.network.blockMetadataService
                          ? "Blocked"
                          : "Allowed",
                      ],
                      ...(sandbox.network.allowedDomains?.length
                        ? [
                            [
                              "Allowed domains",
                              sandbox.network.allowedDomains.join(", "),
                            ],
                          ]
                        : []),
                    ]
                  : []),
                ...(sandbox.mcpServers?.length
                  ? [
                      [
                        "MCP servers",
                        sandbox.mcpServers
                          .map((server) => server.name)
                          .join(", "),
                      ],
                    ]
                  : []),
              ].map(([label, value]) => (
                <TableRow key={label}>
                  <TableCell className="w-48 text-muted-foreground">
                    {label}
                  </TableCell>
                  <TableCell className="break-all">{value}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Labels</CardTitle>
        </CardHeader>
        <CardContent>
          {Object.entries(sandbox.labels ?? {}).length ? (
            <Table>
              <TableBody>
                {Object.entries(sandbox.labels ?? {}).map(([key, value]) => (
                  <TableRow key={key}>
                    <TableCell className="w-48 text-muted-foreground">
                      {key}
                    </TableCell>
                    <TableCell className="break-all">{value}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>No labels</EmptyTitle>
                <EmptyDescription>
                  This sandbox has no reported labels.
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </CardContent>
      </Card>
    </div>
  );
  return (
    <ConsoleLayout breadcrumb={<SandboxBreadcrumb name={sandbox.name} />}>
      <div className="mx-auto w-full max-w-7xl">
        <header className="mb-6 flex flex-col justify-between gap-4 sm:flex-row sm:items-center">
          <div>
            <h1 className="text-3xl font-medium tracking-tight">
              {sandbox.name}
            </h1>
            <p className="mt-2 text-sm text-muted-foreground">
              Sandbox environment
            </p>
          </div>
          <StatusBadge status={sandboxDisplayStatus(sandbox)} />
        </header>
        <SandboxDetail
          name={name}
          phase={sandbox.phase}
          suspend={sandbox.suspend}
          suspensionPhase={sandbox.suspensionPhase}
          canSuspend={canSuspend}
          logsUrl={`/api/gateway/sandboxes/${encodeURIComponent(name)}/logs`}
          overview={details}
          workspace={
            <SandboxFiles
              key={`${name}:${workspaceMountPath}`}
              name={name}
              rootPath={workspaceMountPath}
              enabled={running}
              readOnly={readOnly}
            />
          }
          sessions={
            <SandboxSessions
              key={name}
              name={name}
              enabled={running}
              workingDir={workspaceMountPath}
            />
          }
          configuration={configuration}
        />
      </div>
    </ConsoleLayout>
  );
}
