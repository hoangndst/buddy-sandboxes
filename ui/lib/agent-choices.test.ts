import assert from "node:assert/strict";
import test from "node:test";
import { agentChoices } from "./agent-choices.ts";

const agents = [
  { id: "newest", ownerNamespace: "team", enabled: false },
  { id: "mine", ownerNamespace: "team", enabled: true },
  { id: "old-api", ownerNamespace: "team" },
  { id: "elsewhere", ownerNamespace: "other", enabled: true },
  { id: "platform", ownerKind: "platform", enabled: true },
];
const ids = (keep?: string) => agentChoices(agents, "team", keep).map((agent) => agent.id);

test("offers only enabled agents of this namespace and the platform", () => {
  assert.deepEqual(ids(), ["mine", "old-api", "platform"]);
});

test("keeps the agent that an existing schedule uses", () => {
  assert.deepEqual(ids("newest"), ["newest", "mine", "old-api", "platform"]);
});
