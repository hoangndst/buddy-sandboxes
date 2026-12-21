import type { EventData } from "./execution-events.ts";

export type ElicitationFieldType = "string" | "number" | "integer" | "boolean";

export type ElicitationChoice = {
  value: string;
  label: string;
  rawValue: unknown;
  kind?: string;
};

export type ElicitationField = {
  key: string;
  label: string;
  description?: string;
  type: ElicitationFieldType;
  options: ElicitationChoice[];
  required: boolean;
};

type RawSchemaProperty = {
  type?: string;
  title?: string;
  description?: string;
  enum?: unknown[];
};

type RawSchema = {
  properties?: Record<string, RawSchemaProperty>;
  required?: string[];
};

function normalizeFieldType(raw?: string): ElicitationFieldType {
  switch (raw) {
    case "number":
    case "integer":
    case "boolean":
      return raw;
    default:
      return "string";
  }
}

export function elicitationChoices(values: unknown[]): ElicitationChoice[] {
  return values.map((v, i) => {
    const o =
      typeof v === "object" && v !== null
        ? (v as Record<string, unknown>)
        : undefined;
    const rawValue = o
      ? (o.value ?? o.optionId ?? o.id ?? v)
      : v;
    const value =
      typeof rawValue === "string" ||
      typeof rawValue === "number" ||
      typeof rawValue === "boolean"
        ? String(rawValue)
        : String(i);
    const label = o
      ? String(o.label ?? o.name ?? value)
      : typeof v === "string" ||
          typeof v === "number" ||
          typeof v === "boolean"
        ? String(v)
        : String(i + 1);
    const kind =
      o && typeof o.kind === "string" && o.kind.trim()
        ? o.kind.trim()
        : undefined;
    return kind !== undefined
      ? { value, label, rawValue, kind }
      : { value, label, rawValue };
  });
}

export function elicitationFields(request: EventData): ElicitationField[] {
  const schema = (request.requestedSchema ??
    request.requested_schema ??
    {}) as RawSchema;
  if (!schema.properties || typeof schema.properties !== "object") {
    return [
      {
        key: "answer",
        label: "Answer",
        type: "string",
        options: elicitationChoices(request.options ?? []),
        required: true,
      },
    ];
  }
  const required = new Set(Array.isArray(schema.required) ? schema.required : []);
  return Object.entries(schema.properties).map(([key, prop]) => {
    const type = normalizeFieldType(prop?.type);
    const rawOptions = Array.isArray(prop?.enum) ? prop.enum : [];
    const options =
      rawOptions.length > 0
        ? elicitationChoices(rawOptions)
        : type === "boolean"
          ? [
              { value: "true", label: "Yes", rawValue: true },
              { value: "false", label: "No", rawValue: false },
            ]
          : [];
    return {
      key,
      label: prop?.title ?? key,
      description:
        typeof prop?.description === "string" ? prop.description : undefined,
      type,
      options,
      required: required.has(key),
    };
  });
}

export function coerceElicitationAnswers(
  fields: ElicitationField[],
  raw: Record<string, string>,
): { answers: Record<string, unknown>; error?: string } {
  const answers: Record<string, unknown> = {};
  for (const field of fields) {
    const value = raw[field.key] ?? "";
    const trimmed = value.trim();
    if (!trimmed) {
      if (field.required) {
        return { answers, error: `${field.label} is required.` };
      }
      continue;
    }
    if (field.options.length > 0) {
      const match = field.options.find((o) => o.value === value);
      if (match) {
        answers[field.key] = match.rawValue;
        continue;
      }
    }
    switch (field.type) {
      case "boolean": {
        if (trimmed === "true") {
          answers[field.key] = true;
        } else if (trimmed === "false") {
          answers[field.key] = false;
        } else {
          return {
            answers,
            error: `${field.label} must be true or false.`,
          };
        }
        break;
      }
      case "integer": {
        const num = Number(trimmed);
        if (!Number.isInteger(num)) {
          return {
            answers,
            error: `${field.label} must be an integer.`,
          };
        }
        answers[field.key] = num;
        break;
      }
      case "number": {
        const num = Number(trimmed);
        if (!Number.isFinite(num)) {
          return {
            answers,
            error: `${field.label} must be a valid number.`,
          };
        }
        answers[field.key] = num;
        break;
      }
      default:
        answers[field.key] = value;
    }
  }
  return { answers };
}
