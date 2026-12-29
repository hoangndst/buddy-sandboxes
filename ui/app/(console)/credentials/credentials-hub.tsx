"use client";

import { useState } from "react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CredentialsConsole } from "./credentials-console";
import { ConnectorCredentials } from "./connector-credentials";

export function CredentialsHub({ canManageNamespace, initialTab = "keys" }: { canManageNamespace: boolean; initialTab?: "keys" | "connectors" }) {
  const [tab, setTab] = useState<string>(initialTab);
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Tabs value={tab} onValueChange={(next) => { if (next) setTab(next); }}>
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
