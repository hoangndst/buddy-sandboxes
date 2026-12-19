"use client";
import { GlobeIcon, ArrowSquareOutIcon } from "@phosphor-icons/react";
import { Trace, TraceLine, TraceIcon, TraceTitle } from "@/components/ui/trace";
import { safeSourceUrl, type Source } from "@/lib/ai-elements";
import { ActivityStep } from "./activity-step";
export function Sources({ sources }: { sources: Source[] }) {
  const safe = sources.filter((s) => safeSourceUrl(s.url));
  if (!safe.length) return null;
  return (
    <ActivityStep title={`${safe.length} sources`} icon={GlobeIcon}>
      <Trace>
        {safe.map((source, i) => (
          <a
            key={i}
            href={safeSourceUrl(source.url)}
            target="_blank"
            rel="noreferrer"
          >
            <TraceLine>
              <TraceIcon>
                <ArrowSquareOutIcon />
              </TraceIcon>
              <TraceTitle>{source.title}</TraceTitle>
            </TraceLine>
          </a>
        ))}
      </Trace>
    </ActivityStep>
  );
}
