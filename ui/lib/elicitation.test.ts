import assert from "node:assert/strict";
import test from "node:test";
import {
  coerceElicitationAnswers,
  elicitationChoices,
  elicitationFields,
} from "./elicitation.ts";

test("preserves schema types, typed enums, and boolean defaults", () => {
  const fields = elicitationFields({
    requestedSchema: {
      properties: {
        retries: { type: "integer", title: "Retries" },
        threshold: { type: "number", title: "Threshold" },
        confirm: { type: "boolean", title: "Confirm" },
        level: { type: "integer", enum: [1, 2, 3] },
        flag: { type: "boolean", enum: [true, false] },
        env: { type: "string", enum: ["dev", "prod"] },
      },
      required: ["retries", "confirm", "level"],
    },
  });

  assert.deepEqual(
    fields.map((f) => ({
      key: f.key,
      type: f.type,
      required: f.required,
      rawValues: f.options.map((o) => o.rawValue),
    })),
    [
      { key: "retries", type: "integer", required: true, rawValues: [] },
      { key: "threshold", type: "number", required: false, rawValues: [] },
      {
        key: "confirm",
        type: "boolean",
        required: true,
        rawValues: [true, false],
      },
      { key: "level", type: "integer", required: true, rawValues: [1, 2, 3] },
      {
        key: "flag",
        type: "boolean",
        required: false,
        rawValues: [true, false],
      },
      { key: "env", type: "string", required: false, rawValues: ["dev", "prod"] },
    ],
  );
});

test("coerces answers back to their schema types and omits blank optionals", () => {
  const fields = elicitationFields({
    requested_schema: {
      properties: {
        retries: { type: "integer" },
        threshold: { type: "number" },
        confirm: { type: "boolean" },
        level: { type: "integer", enum: [10, 20] },
        note: { type: "string" },
      },
      required: ["retries", "confirm", "level"],
    },
  });

  const ok = coerceElicitationAnswers(fields, {
    retries: "3",
    threshold: "0.75",
    confirm: "false",
    level: "20",
    note: "",
  });
  assert.equal(ok.error, undefined);
  assert.deepEqual(ok.answers, {
    retries: 3,
    threshold: 0.75,
    confirm: false,
    level: 20,
  });

  const badInt = coerceElicitationAnswers(fields, {
    retries: "1.5",
    confirm: "true",
    level: "10",
  });
  assert.match(badInt.error ?? "", /integer/i);

  const badNum = coerceElicitationAnswers(fields, {
    retries: "2",
    threshold: "nope",
    confirm: "true",
    level: "10",
  });
  assert.match(badNum.error ?? "", /number/i);

  const missingReq = coerceElicitationAnswers(fields, {
    retries: "2",
    confirm: "",
    level: "10",
  });
  assert.match(missingReq.error ?? "", /required/i);
});

test("preserves object option raw values and falls back to answer field", () => {
  assert.deepEqual(
    elicitationChoices([
      { value: 42, label: "Forty-two" },
      { optionId: "yes", name: "Yes please" },
      { optionId: "once", name: "Allow once", kind: "allow_once" },
    ]),
    [
      { value: "42", label: "Forty-two", rawValue: 42 },
      { value: "yes", label: "Yes please", rawValue: "yes" },
      { value: "once", label: "Allow once", rawValue: "once", kind: "allow_once" },
    ],
  );

  const fallback = elicitationFields({ options: ["a", "b"] });
  assert.equal(fallback.length, 1);
  assert.equal(fallback[0].key, "answer");
  assert.equal(fallback[0].required, true);
  assert.equal(fallback[0].options.length, 2);
});
