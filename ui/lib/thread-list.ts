export const threadStatuses = ["active", "archived", "all"] as const;
export type ThreadStatusFilter = (typeof threadStatuses)[number];

export const threadPageSize = 20;

export function threadStatusFilter(value: unknown): ThreadStatusFilter {
  return threadStatuses.find((status) => status === value) ?? "active";
}

type ThreadList = { agentId?: string; status: ThreadStatusFilter; page?: number };

// The console URL for one page of threads. Defaults stay out of the URL.
export function threadsHref({ agentId, status, page = 1 }: ThreadList) {
  const query = new URLSearchParams({
    ...(agentId ? { agent: agentId } : {}),
    ...(status === "active" ? {} : { status }),
    ...(page > 1 ? { page: String(page) } : {}),
  }).toString();
  return query ? `/threads?${query}` : "/threads";
}

// The API filters before it cuts the page, so the status must go with the request.
export function threadsApiPath({ agentId = "", status, page = 1 }: ThreadList) {
  return "threads?" + new URLSearchParams({
    agentId,
    ...(status === "all" ? {} : { status }),
    limit: String(threadPageSize),
    offset: String((page - 1) * threadPageSize),
  });
}
