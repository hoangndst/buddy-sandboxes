"use client";
import { useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Confirmation } from "./confirmation";
import { StatusBadge } from "@/components/status-badge";
import { statusPresentation } from "@/lib/status";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { type EventData } from "@/lib/execution-events";
import { readGatewayError } from "@/lib/gateway-error";

export function inputDecisionLabel(decision?: string) {
  return statusPresentation(decision || "submitted").label;
}
export function ApprovalCard({
  executionId,
  request,
  resolved,
  onResolved,
}: {
  executionId: string;
  request: EventData;
  resolved?: boolean;
  onResolved: (mode: string) => void;
}) {
  const [result, setResult] = useState("");
  const [busy, setBusy] = useState(false);
  const submitting = useRef(false);
  const [message, setMessage] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const approval = [
    "approval",
    "permission",
    "command",
    "command_execution",
    "file",
    "file_change",
  ].includes(request.kind ?? "");
  const schema = (request.requestedSchema ??
    request.requested_schema ??
    {}) as {
    properties?: Record<
      string,
      { title?: string; description?: string; enum?: string[] }
    >;
    required?: string[];
  };
  const fields = schema.properties
    ? Object.entries(schema.properties).map(([key, value]) => ({
        key,
        label: value.title ?? key,
        options: value.enum ?? [],
        required: schema.required?.includes(key) ?? false,
      }))
    : [
        {
          key: "answer",
          label: "Answer",
          options: request.options ?? [],
          required: true,
        },
      ];
  function choices(values: unknown[]) {
    return values.map((v, i) => {
      const o =
        typeof v === "object" && v ? (v as Record<string, unknown>) : {};
      return {
        value: String(
          o.value ?? o.optionId ?? o.id ?? (typeof v === "string" ? v : i),
        ),
        label: String(o.label ?? o.name ?? (typeof v === "string" ? v : i + 1)),
      };
    });
  }
  async function submit(decision?: string) {
    if (submitting.current || resolved || result || !request.request_id) return;
    submitting.current = true;
    setBusy(true);
    setError("");
    try {
      const response = await fetch(
        `/api/gateway/executions/${encodeURIComponent(executionId)}/input`,
        {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({
            request_id: request.request_id,
            ...(decision ? { decision } : { answers }),
            ...(message ? { message } : {}),
          }),
        },
      );
      if (response.status === 409) {
        setResult("Resolved in another tab or expired");
        onResolved("conflict");
        return;
      }
      if (response.status !== 202)
        throw new Error(await readGatewayError(response));
      const body = (await response.json()) as { mode: string };
      setResult(inputDecisionLabel(decision));
      onResolved(body.mode);
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : "Could not submit input",
      );
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }
  if (resolved || result)
    return (
      <StatusBadge
        status={result || "completed"}
        label={result || "Resolved"}
      />
    );
  const isCommandApproval = ["command", "command_execution"].includes(
    request.kind ?? "",
  );
  const inputObj =
    request.input && typeof request.input === "object"
      ? (request.input as Record<string, unknown>)
      : undefined;
  const rawCommand =
    (typeof request.command === "string" && request.command) ||
    (typeof inputObj?.command === "string" && inputObj.command) ||
    (typeof request.input === "string" && request.input) ||
    (typeof request.tool === "string" && request.tool) ||
    "";
  return (
    <Confirmation
      icon={isCommandApproval ? "command" : "permission"}
      title={
        approval ? (
          rawCommand ? (
            <span className="font-mono text-xs">{`Run ${rawCommand}?`}</span>
          ) : (
            "Permission required"
          )
        ) : (
          <>
            Question
            {request.tool ? `: ${request.tool}` : ""}
          </>
        )
      }
      description={
        approval ? "The command runs in this sandbox." : undefined
      }
      actions={
        <>
          {approval ? (
            <>
              <Button
                size="sm"
                variant="outline"
                disabled={busy}
                onClick={() => void submit("deny")}
              >
                Deny
              </Button>
              <Button
                size="sm"
                disabled={busy}
                onClick={() => void submit("approve")}
              >
                Approve
              </Button>
            </>
          ) : (
            <Button
              size="sm"
              disabled={
                busy ||
                fields.some((f) => f.required && !answers[f.key]?.trim())
              }
              onClick={() => void submit()}
            >
              Submit
            </Button>
          )}
        </>
      }
    >
      {request.prompt && (
        <p className="whitespace-pre-wrap wrap-anywhere text-xs text-muted-foreground">
          {request.prompt}
        </p>
      )}
      {!approval && request.input != null && (
        <CodeBlock size="sm">
          <CodeBlockContent wrap className="max-h-64">
            {typeof request.input === "string"
              ? request.input
              : JSON.stringify(request.input, null, 2)}
          </CodeBlockContent>
        </CodeBlock>
      )}
      {!approval && (
        <FieldGroup>
          {fields.map((field) => {
            const options = choices(field.options);
            return (
              <Field key={field.key}>
                <FieldLabel>{field.label}</FieldLabel>
                {options.length ? (
                  <Select
                    value={answers[field.key] ?? ""}
                    onValueChange={(v) =>
                      setAnswers({ ...answers, [field.key]: v ?? "" })
                    }
                    items={options}
                  >
                    <SelectTrigger aria-label={field.label}>
                      <SelectValue placeholder="Choose an answer" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {options.map((o) => (
                          <SelectItem key={o.value} value={o.value}>
                            {o.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                ) : (
                  <Textarea
                    aria-label={field.label}
                    value={answers[field.key] ?? ""}
                    onChange={(e) =>
                      setAnswers({ ...answers, [field.key]: e.target.value })
                    }
                  />
                )}
              </Field>
            );
          })}
          <Field>
            <FieldLabel>Note (optional)</FieldLabel>
            <Input
              aria-label="Note (optional)"
              value={message}
              onChange={(e) => setMessage(e.target.value)}
              maxLength={1000}
            />
          </Field>
        </FieldGroup>
      )}
      {error && (
        <Alert variant="destructive">
          <AlertTitle>{error}</AlertTitle>
        </Alert>
      )}
    </Confirmation>
  );
}
