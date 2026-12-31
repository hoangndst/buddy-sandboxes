"use client";

import { useTabState } from "@/hooks/use-query-state";
import { credentialTabs } from "@/lib/query-state";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CredentialsConsole } from "./credentials-console";
import { ConnectorCredentials } from "./connector-credentials";

export function CredentialsHub({ canManageNamespace }: { canManageNamespace: boolean }) {
  const [tab, setTab] = useTabState(credentialTabs, "keys");
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList className="no-scrollbar max-w-full overflow-x-auto overflow-y-hidden *:shrink-0">
          <TabsTrigger value="keys">API keys</TabsTrigger>
          <TabsTrigger value="connectors">Connector credentials</TabsTrigger>
        </TabsList>
        <TabsContent retain value="keys" className="pt-4">
          <CredentialsConsole canManageNamespace={canManageNamespace} />
        </TabsContent>
        <TabsContent retain value="connectors" className="pt-4">
          <ConnectorCredentials canManageNamespace={canManageNamespace} />
        </TabsContent>
      </Tabs>
    </div>
  );
}
