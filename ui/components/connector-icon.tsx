"use client";

import { useEffect, useState, useSyncExternalStore, type ComponentType } from "react";
import Image from "next/image";
import { resolveCatalogIcon } from "@/lib/catalog-icon";
import {
  AmazonLogoIcon,
  CodaLogoIcon,
  DatabaseIcon,
  DiscordLogoIcon,
  DropboxLogoIcon,
  FigmaLogoIcon,
  GitBranchIcon,
  GitlabLogoIcon,
  GlobeIcon,
  GoogleDriveLogoIcon,
  GoogleLogoIcon,
  LinkedinLogoIcon,
  MicrosoftExcelLogoIcon,
  MicrosoftOutlookLogoIcon,
  MicrosoftTeamsLogoIcon,
  NotionLogoIcon,
  OpenAiLogoIcon,
  PaypalLogoIcon,
  PlugsIcon,
  RedditLogoIcon,
  ReplitLogoIcon,
  SlackLogoIcon,
  SpotifyLogoIcon,
  StackOverflowLogoIcon,
  StripeLogoIcon,
  TelegramLogoIcon,
  WebhooksLogoIcon,
  WhatsappLogoIcon,
  XLogoIcon,
  YoutubeLogoIcon,
} from "@phosphor-icons/react";
import { GithubMark } from "@/components/icons/github-mark";
import { cn } from "@/lib/utils";

type Glyph = ComponentType<{ className?: string; "aria-hidden"?: boolean | "true" }>;

const glyphs: Record<string, Glyph> = {
  amazon: AmazonLogoIcon,
  aws: AmazonLogoIcon,
  coda: CodaLogoIcon,
  database: DatabaseIcon,
  discord: DiscordLogoIcon,
  dropbox: DropboxLogoIcon,
  excel: MicrosoftExcelLogoIcon,
  figma: FigmaLogoIcon,
  git: GitBranchIcon,
  github: GithubMark,
  gitlab: GitlabLogoIcon,
  google: GoogleLogoIcon,
  "google-drive": GoogleDriveLogoIcon,
  google_drive: GoogleDriveLogoIcon,
  http: GlobeIcon,
  linkedin: LinkedinLogoIcon,
  mcp: PlugsIcon,
  notion: NotionLogoIcon,
  openai: OpenAiLogoIcon,
  outlook: MicrosoftOutlookLogoIcon,
  paypal: PaypalLogoIcon,
  reddit: RedditLogoIcon,
  replit: ReplitLogoIcon,
  slack: SlackLogoIcon,
  spotify: SpotifyLogoIcon,
  stackoverflow: StackOverflowLogoIcon,
  stripe: StripeLogoIcon,
  teams: MicrosoftTeamsLogoIcon,
  telegram: TelegramLogoIcon,
  webhook: WebhooksLogoIcon,
  webhooks: WebhooksLogoIcon,
  whatsapp: WhatsappLogoIcon,
  x: XLogoIcon,
  youtube: YoutubeLogoIcon,
};

const assets: Record<string, { src: string; className?: string }> = {
  anthropic: { src: "/claude.svg" },
  claude: { src: "/claude.svg" },
  vercel: { src: "/vercel.svg", className: "invert dark:invert-0" },
};

export const connectorIconKeys = Object.keys({ ...glyphs, ...assets }).sort();

function subscribeDark(onStoreChange: () => void) {
  const observer = new MutationObserver(onStoreChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
  return () => observer.disconnect();
}

function darkSnapshot() {
  return document.documentElement.classList.contains("dark");
}

export function ConnectorIcon({
  iconKey,
  iconUrl,
  size = "default",
  className,
}: {
  iconKey?: string;
  iconUrl?: string;
  size?: "sm" | "default";
  className?: string;
}) {
  const [failedUrl, setFailedUrl] = useState<string>();
  const dark = useSyncExternalStore(subscribeDark, darkSnapshot, () => false);
  const [resolved, setResolved] = useState<{ key: string; src: string; invert: boolean }>();
  const key = iconKey?.trim().toLowerCase() ?? "";
  const Glyph = Object.hasOwn(glyphs, key) ? glyphs[key] : undefined;
  const asset = Object.hasOwn(assets, key) ? assets[key] : undefined;
  const remote = iconUrl?.startsWith("https://") ? iconUrl : undefined;
  const requestKey = remote ? `${remote}|${dark ? "dark" : "light"}` : "";
  const box = size === "sm" ? "size-[18px]" : "size-8 rounded-md border bg-muted/40";
  const glyph = size === "sm" ? "size-[18px]" : "size-4";

  useEffect(() => {
    if (!remote || Glyph || asset) return;
    let cancelled = false;
    void resolveCatalogIcon(remote, dark).then((next) => {
      if (!cancelled) setResolved({ key: requestKey, src: next.src, invert: next.invert });
    });
    return () => {
      cancelled = true;
    };
  }, [remote, dark, Glyph, asset, requestKey]);

  const current = resolved?.key === requestKey ? resolved : undefined;
  const remoteSrc = current && current.src !== failedUrl ? current.src : remote && remote !== failedUrl && !current ? remote : undefined;

  return (
    <span aria-hidden="true" className={cn("flex shrink-0 items-center justify-center overflow-hidden text-foreground", box, className)}>
      {Glyph ? (
        <Glyph className={glyph} aria-hidden="true" />
      ) : asset ? (
        <Image src={asset.src} alt="" width={24} height={24} unoptimized className={cn(glyph, "object-contain", asset.className)} />
      ) : remoteSrc ? (
        // Catalog icons are remote HTTPS URLs from the API.
        // eslint-disable-next-line @next/next/no-img-element
        <img src={remoteSrc} alt="" referrerPolicy="no-referrer" loading="lazy" className={cn("size-full object-contain", size !== "sm" && "p-1", current?.invert && "invert")} onError={() => setFailedUrl(remoteSrc)} />
      ) : (
        <PlugsIcon className={cn(glyph, "text-muted-foreground")} aria-hidden="true" />
      )}
    </span>
  );
}
