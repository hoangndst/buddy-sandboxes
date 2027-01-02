const approvedReplay = "The user approved your pending call to ";
const declinedReplay = "The user declined your pending approval (";

export type ReplayPromptTurn = {
  prompt?: string | null;
  idempotencyKey?: string | null;
};

export function isReplayPrompt(turn: ReplayPromptTurn) {
  if ((turn.idempotencyKey ?? "").startsWith("approval-replay:")) return true;
  const text = (turn.prompt ?? "").trim();
  return text.startsWith(approvedReplay) || text.startsWith(declinedReplay);
}

export function threadTaskKeysPath(threadId: string, offset = 0) {
  return `tasks?${new URLSearchParams({ threadId, limit: "100", offset: String(offset) })}`;
}

export function applyTaskKeys<T extends { taskId: string }>(
  turns: T[],
  tasks: { id?: string; idempotencyKey?: string | null }[],
): (T & { idempotencyKey?: string })[] {
  const keys = new Map<string, string>();
  for (const task of tasks) {
    if (task.id && typeof task.idempotencyKey === "string" && task.idempotencyKey) {
      keys.set(task.id, task.idempotencyKey);
    }
  }
  return turns.map((turn) => {
    const existing = "idempotencyKey" in turn && typeof turn.idempotencyKey === "string" ? turn.idempotencyKey : undefined;
    const idempotencyKey = keys.get(turn.taskId) ?? existing;
    return idempotencyKey ? { ...turn, idempotencyKey } : turn;
  });
}
