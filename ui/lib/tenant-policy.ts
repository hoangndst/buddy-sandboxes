export const QUOTA_KEYS = [
  "pods",
  "persistentvolumeclaims",
  "requests.storage",
  "requests.cpu",
  "requests.memory",
  "limits.cpu",
  "limits.memory",
] as const;

export type QuotaKey = (typeof QUOTA_KEYS)[number];

export const QUOTA_LABELS: Record<QuotaKey, string> = {
  pods: "Pods",
  persistentvolumeclaims: "Persistent volume claims",
  "requests.storage": "Storage requests",
  "requests.cpu": "CPU requests",
  "requests.memory": "Memory requests",
  "limits.cpu": "CPU limits",
  "limits.memory": "Memory limits",
};

export type TenantPolicy = {
  resourceQuota: Record<string, string>;
  defaultRequests: Record<string, string>;
  defaultLimits: Record<string, string>;
};

export type NamespacePolicy = {
  namespace: string;
  policyVersion?: string;
  customOverride: boolean;
  policy: TenantPolicy;
  usage?: Record<string, string>;
  hard?: Record<string, string>;
  updatedAt?: string;
};

export type PolicyDraft = {
  pods: string;
  persistentvolumeclaims: string;
  requestsStorage: string;
  requestsCpu: string;
  requestsMemory: string;
  limitsCpu: string;
  limitsMemory: string;
  defaultRequestCpu: string;
  defaultRequestMemory: string;
  defaultLimitCpu: string;
  defaultLimitMemory: string;
};

export function emptyPolicyDraft(): PolicyDraft {
  return {
    pods: "",
    persistentvolumeclaims: "",
    requestsStorage: "",
    requestsCpu: "",
    requestsMemory: "",
    limitsCpu: "",
    limitsMemory: "",
    defaultRequestCpu: "",
    defaultRequestMemory: "",
    defaultLimitCpu: "",
    defaultLimitMemory: "",
  };
}

export function draftFromPolicy(policy: TenantPolicy): PolicyDraft {
  return {
    pods: policy.resourceQuota?.pods ?? "",
    persistentvolumeclaims: policy.resourceQuota?.persistentvolumeclaims ?? "",
    requestsStorage: policy.resourceQuota?.["requests.storage"] ?? "",
    requestsCpu: policy.resourceQuota?.["requests.cpu"] ?? "",
    requestsMemory: policy.resourceQuota?.["requests.memory"] ?? "",
    limitsCpu: policy.resourceQuota?.["limits.cpu"] ?? "",
    limitsMemory: policy.resourceQuota?.["limits.memory"] ?? "",
    defaultRequestCpu: policy.defaultRequests?.cpu ?? "",
    defaultRequestMemory: policy.defaultRequests?.memory ?? "",
    defaultLimitCpu: policy.defaultLimits?.cpu ?? "",
    defaultLimitMemory: policy.defaultLimits?.memory ?? "",
  };
}

export function policyFromDraft(draft: PolicyDraft): TenantPolicy {
  return {
    resourceQuota: {
      pods: draft.pods.trim(),
      persistentvolumeclaims: draft.persistentvolumeclaims.trim(),
      "requests.storage": draft.requestsStorage.trim(),
      "requests.cpu": draft.requestsCpu.trim(),
      "requests.memory": draft.requestsMemory.trim(),
      "limits.cpu": draft.limitsCpu.trim(),
      "limits.memory": draft.limitsMemory.trim(),
    },
    defaultRequests: {
      cpu: draft.defaultRequestCpu.trim(),
      memory: draft.defaultRequestMemory.trim(),
    },
    defaultLimits: {
      cpu: draft.defaultLimitCpu.trim(),
      memory: draft.defaultLimitMemory.trim(),
    },
  };
}

export function draftsEqual(a: PolicyDraft, b: PolicyDraft) {
  return (Object.keys(a) as (keyof PolicyDraft)[]).every((key) => a[key] === b[key]);
}

export function changedPolicyPatch(current: TenantPolicy, next: TenantPolicy) {
  const resourceQuota: Record<string, string> = {};
  const defaultRequests: Record<string, string> = {};
  const defaultLimits: Record<string, string> = {};
  for (const key of QUOTA_KEYS) {
    const value = next.resourceQuota[key] ?? "";
    if (value !== (current.resourceQuota[key] ?? "")) resourceQuota[key] = value;
  }
  for (const key of ["cpu", "memory"] as const) {
    if ((next.defaultRequests[key] ?? "") !== (current.defaultRequests[key] ?? "")) {
      defaultRequests[key] = next.defaultRequests[key] ?? "";
    }
    if ((next.defaultLimits[key] ?? "") !== (current.defaultLimits[key] ?? "")) {
      defaultLimits[key] = next.defaultLimits[key] ?? "";
    }
  }
  return {
    ...(Object.keys(resourceQuota).length ? { resourceQuota } : {}),
    ...(Object.keys(defaultRequests).length ? { defaultRequests } : {}),
    ...(Object.keys(defaultLimits).length ? { defaultLimits } : {}),
  };
}

export function quotaLabel(key: string) {
  return QUOTA_LABELS[key as QuotaKey] ?? key;
}
