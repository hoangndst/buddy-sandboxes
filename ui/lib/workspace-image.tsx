"use client";

import { useEffect, useState } from "react";
import { FileIcon } from "@/lib/file-icons";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { cn } from "@/lib/utils";

const IMAGE_MIME_BY_EXT: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
  svg: "image/svg+xml",
  ico: "image/x-icon",
  bmp: "image/bmp",
  avif: "image/avif",
};

export function imageMimeForPath(path: string): string | null {
  const base = (path.split("/").pop() ?? path).toLowerCase();
  const dot = base.lastIndexOf(".");
  if (dot < 0 || dot === base.length - 1) return null;
  const ext = base.slice(dot + 1);
  return Object.hasOwn(IMAGE_MIME_BY_EXT, ext) ? IMAGE_MIME_BY_EXT[ext] : null;
}

export function WorkspaceImage({
  sandboxName,
  path,
  alt,
  width,
  height,
  className,
  onClick,
}: {
  sandboxName: string;
  path: string;
  alt?: string;
  width?: number | string;
  height?: number | string;
  className?: string;
  onClick?: () => void;
}) {
  const mime = imageMimeForPath(path);
  const [state, setState] = useState<{ key: string; url: string } | null>(null);
  const [failedKey, setFailedKey] = useState<string | null>(null);
  const requestKey = `${sandboxName}:${path}`;

  useEffect(() => {
    if (!sandboxName || !path || !mime) return;
    const controller = new AbortController();
    let objectUrl: string | null = null;
    const params = new URLSearchParams({ path, download: "true" });
    void gatewayClientFetch(
      `/api/gateway/sandboxes/${encodeURIComponent(sandboxName)}/files/content?${params}`,
      { cache: "no-store", signal: controller.signal },
    )
      .then(async (response) => {
        if (!response.ok) throw new Error("Image unavailable");
        const bytes = await response.arrayBuffer();
        if (controller.signal.aborted) return;
        const blob = new Blob([bytes], { type: mime });
        objectUrl = URL.createObjectURL(blob);
        setState({ key: requestKey, url: objectUrl });
      })
      .catch(() => {
        if (!controller.signal.aborted) setFailedKey(requestKey);
      });
    return () => {
      controller.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [sandboxName, path, mime, requestKey]);

  const url = state?.key === requestKey ? state.url : null;
  const failed = !mime || failedKey === requestKey;

  if (url) {
    const img = (
      // eslint-disable-next-line @next/next/no-img-element
      <img
        src={url}
        alt={alt ?? (path.split("/").pop() || path)}
        width={width}
        height={height}
        className={cn("max-w-full object-contain", className)}
      />
    );
    if (onClick) {
      return (
        <button
          type="button"
          onClick={onClick}
          className="inline-flex cursor-pointer items-center"
        >
          {img}
        </button>
      );
    }
    return img;
  }

  const label = alt?.trim() || (path.split("/").pop() ?? path);
  if (onClick) {
    return (
      <button
        type="button"
        onClick={onClick}
        className={cn(
          "my-1 inline-flex items-center gap-1.5 border bg-muted/40 px-2 py-1 font-mono text-xs text-foreground transition-colors hover:bg-muted",
          className,
        )}
      >
        <FileIcon name={path} className="size-3.5" />
        <span>{label}</span>
      </button>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
      <FileIcon name={path} className="size-3.5" />
      <span>{failed ? label : `Loading ${label}…`}</span>
    </span>
  );
}
