"use client";

import { useState, type ComponentType } from "react";
import Image from "next/image";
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
  const key = iconKey?.trim().toLowerCase() ?? "";
  const Glyph = Object.hasOwn(glyphs, key) ? glyphs[key] : undefined;
  const asset = Object.hasOwn(assets, key) ? assets[key] : undefined;
  const remote = iconUrl?.startsWith("https://") && iconUrl !== failedUrl ? iconUrl : undefined;
  const box = size === "sm" ? "size-[18px]" : "size-8 rounded-md border bg-muted/40";
  const glyph = size === "sm" ? "size-[18px]" : "size-4";

  return (
    <span aria-hidden="true" className={cn("flex shrink-0 items-center justify-center overflow-hidden text-foreground", box, className)}>
      {Glyph ? (
        <Glyph className={glyph} aria-hidden="true" />
      ) : asset ? (
        <Image src={asset.src} alt="" width={24} height={24} unoptimized className={cn(glyph, "object-contain", asset.className)} />
      ) : remote ? (
        // Catalog icons are remote HTTPS URLs from the API.
        // eslint-disable-next-line @next/next/no-img-element
        <img src={remote} alt="" referrerPolicy="no-referrer" loading="lazy" className={cn("size-full object-contain", size !== "sm" && "p-1")} onError={() => setFailedUrl(remote)} />
      ) : (
        <PlugsIcon className={cn(glyph, "text-muted-foreground")} aria-hidden="true" />
      )}
    </span>
  );
}
