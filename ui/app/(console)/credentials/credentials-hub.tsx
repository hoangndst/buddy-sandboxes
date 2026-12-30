"use client";

import { usePathname, useSearchParams } from "next/navigation";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CredentialsConsole } from "./credentials-console";
import { ConnectorCredentials } from "./connector-credentials";

export function CredentialsHub({ canManageNamespace }: { canManageNamespace: boolean }) {
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const tab = searchParams.get("tab") === "connectors" ? "connectors" : "keys";

  function changeTab(value: string) {
    const params = new URLSearchParams(searchParams.toString());
    if (value === "keys") params.delete("tab");
    else params.set("tab", value);
    const query = params.toString();
    window.history.pushState(null, "", query ? `${pathname}?${query}` : pathname);
  }

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Tabs value={tab} onValueChange={(next) => { if (next) changeTab(next); }}>
        <TabsList className="max-w-full overflow-x-auto">
          <TabsTrigger value="keys">API keys</TabsTrigger>
          <TabsTrigger value="connectors">Connector credentials</TabsTrigger>
        </TabsList>
        <TabsContent value="keys" className="pt-4">
          <CredentialsConsole canManageNamespace={canManageNamespace} />
        </TabsContent>
        <TabsContent value="connectors" className="pt-4">
          <ConnectorCredentials canManageNamespace={canManageNamespace} />
        </TabsContent>
      </Tabs>
    </div>
  );
}
