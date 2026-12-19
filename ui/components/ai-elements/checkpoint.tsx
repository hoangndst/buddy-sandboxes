"use client";
import { FlagIcon } from "@phosphor-icons/react";
import { Marker, MarkerContent, MarkerIcon } from "@/components/ui/marker";
import { Button } from "@/components/ui/button";
export function Checkpoint({
  label,
  onRestore,
}: {
  label: string;
  onRestore?: () => void;
}) {
  return (
    <Marker variant="separator">
      <MarkerContent className="inline-flex items-center gap-2">
        <MarkerIcon>
          <FlagIcon />
        </MarkerIcon>
        {label}
        {onRestore && (
          <Button size="xs" variant="outline" onClick={onRestore}>
            Restore
          </Button>
        )}
      </MarkerContent>
    </Marker>
  );
}
