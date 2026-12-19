"use client";
import { FlaskIcon } from "@phosphor-icons/react";
import { Trace } from "@/components/ui/trace";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { ActivityStep } from "./activity-step";
export type TestResult = { name: string; status: string; error?: string };
export type TestSuite = { name: string; tests: TestResult[] };
export function TestResults({ suites }: { suites: TestSuite[] }) {
  const tests = suites.flatMap((s) => s.tests);
  const failed = tests.filter((t) =>
    ["failed", "error"].includes(t.status),
  ).length;
  return (
    <ActivityStep
      title={`${tests.length} tests, ${failed} failed`}
      status={failed ? "failed" : "completed"}
      icon={FlaskIcon}
      defaultOpen={failed > 0}
    >
      <Trace>
        {suites.map((s, i) => (
          <ActivityStep key={i} title={s.name} defaultOpen>
            <Trace>
              {s.tests.map((t, j) => (
                <ActivityStep
                  key={j}
                  title={t.name}
                  status={t.status}
                  defaultOpen={!!t.error}
                >
                  {t.error && (
                    <CodeBlock size="sm" variant="destructive">
                      <CodeBlockContent wrap className="max-h-64">
                        {t.error}
                      </CodeBlockContent>
                    </CodeBlock>
                  )}
                </ActivityStep>
              ))}
            </Trace>
          </ActivityStep>
        ))}
      </Trace>
    </ActivityStep>
  );
}
