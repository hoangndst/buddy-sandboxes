"use client";

import { StatusBadge } from "@/components/status-badge";

import { useCallback, useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { useTheme } from "@teispace/next-themes";
import { useAppearance } from "@/hooks/use-appearance";
import { preferences } from "@/lib/appearance";
import { ArrowClockwise, ArrowsIn, ArrowsOut, Minus, Plus, SlidersHorizontal, TerminalWindow } from "@phosphor-icons/react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Button } from "@/components/ui/button";
import { readGatewayError } from "@/lib/gateway-error";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/toast";
import { Spinner } from "@/components/ui/spinner";
import { Separator } from "@/components/ui/separator";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";

const shells = [
  { value: "/bin/bash", label: "bash" },
  { value: "/bin/sh", label: "sh" },
  { value: "/bin/zsh", label: "zsh" },
  { value: "/bin/ash", label: "ash" },
] as const;

function ToolbarButton({ label, onClick, disabled, children }: { label: string; onClick: () => void; disabled?: boolean; children: React.ReactNode }) {
  return (
    <Tooltip>
      <TooltipTrigger render={<Button size="icon-xs" variant="ghost" aria-label={label} disabled={disabled} onClick={onClick} />}>
        {children}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

type TerminalStatus = "connecting" | "connected" | "disconnected" | "exited" | "unavailable";
const terminalFonts = {
  system: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
  cascadia: '"Cascadia Code PL", "Cascadia Code", ui-monospace, monospace',
  menlo: "Menlo, Monaco, monospace",
  courier: '"Courier New", monospace',
} as const;
const terminalFontLabels = {
  system: "System Monospace",
  cascadia: "Cascadia Code PL",
  menlo: "Menlo",
  courier: "Courier New",
} as const;
export function BrowserTerminal({ name, wsOrigin, enabled, hostClassName = "h-96", sessionId, workingDir = "/workspace" }: { name: string; wsOrigin: string; enabled: boolean; hostClassName?: string; sessionId?: string; workingDir?: string }) {
  const host = useRef<HTMLDivElement>(null);
  const frame = useRef<HTMLDivElement>(null);
  const socket = useRef<WebSocket | null>(null);
  const terminalRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const fontOptions = useRef<{ size: number; family: string }>({ size: 12, family: terminalFonts.system });
  const { resolvedTheme } = useTheme();
  const palette = useAppearance(preferences.theme).id;
  const router = useRouter();
  const [status, setStatus] = useState<TerminalStatus>("connecting");
  const [attempt, setAttempt] = useState(0);
  const [command, setCommand] = useState("/bin/sh");
  const [starting, setStarting] = useState(false);
  const [fontSize, setFontSize] = useState(12);
  const [font, setFont] = useState<keyof typeof terminalFonts>("system");
  const [fullscreen, setFullscreen] = useState(false);
  const connect = useCallback(() => setAttempt((value) => value + 1), []);

  async function startSession() {
    setStarting(true);
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ command: [command], workingDir, tty: true }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      const session = await response.json() as { id?: string };
      if (!session.id) throw new Error("The API did not return a terminal session ID");
      router.replace(`/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(session.id)}`);
    } catch (error) {
      toast.add({ title: "Could not start terminal", description: error instanceof Error ? error.message : undefined, type: "error" });
      setStarting(false);
    }
  }

  useEffect(() => {
    if (!enabled || !sessionId || !host.current) return;
    const activeSessionId = sessionId;

    let disposed = false;
    const styles = getComputedStyle(host.current);
    const foreground = styles.getPropertyValue("--foreground").trim();
    const terminal = new Terminal({ convertEol: true, cursorBlink: false, fontFamily: fontOptions.current.family, fontSize: fontOptions.current.size, letterSpacing: 0, lineHeight: 1.15, theme: { background: styles.getPropertyValue("--background").trim(), foreground, cursor: foreground } });
    terminalRef.current = terminal;
    const fit = new FitAddon();
    fitRef.current = fit;
    terminal.loadAddon(fit);
    terminal.open(host.current);
    terminal.element?.querySelector<HTMLElement>(".xterm-viewport")?.style.setProperty("background-color", styles.getPropertyValue("--background").trim(), "important");
    terminal.element?.style.setProperty("padding", "8px 8px 20px");
    fit.fit();
    setStatus("connecting");

    const sendResize = () => {
      const ws = socket.current;
      if (ws?.readyState === WebSocket.OPEN) {
        const data = new TextEncoder().encode(JSON.stringify({ cols: terminal.cols, rows: terminal.rows }));
        const frame = new Uint8Array(data.length + 1);
        frame[0] = 4;
        frame.set(data, 1);
        ws.send(frame);
      }
    };
    const resizeObserver = new ResizeObserver(() => {
      fit.fit();
      sendResize();
    });
    resizeObserver.observe(host.current);
    const input = terminal.onData((data) => {
      const ws = socket.current;
      if (ws?.readyState !== WebSocket.OPEN) return;
      const bytes = new TextEncoder().encode(data);
      const frame = new Uint8Array(bytes.length + 1);
      frame[0] = 0;
      frame.set(bytes, 1);
      ws.send(frame);
    });
    const resized = terminal.onResize(sendResize);

    async function start() {
      try {
        // Skip minting a ticket for a mount that is torn down right away.
        await Promise.resolve();
        if (disposed) return;
        const response = await fetch("/api/gateway/ws-tickets", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ purpose: "session-stream", targetId: `${name}/${activeSessionId}|lease=1|mode=rw|follow=1` }),
        });
        if (!response.ok) throw new Error(`Could not start terminal (${response.status})`);
        const { ticket } = await response.json() as { ticket?: string };
        if (!ticket) throw new Error("The API did not return a terminal ticket");
        if (disposed) return;

        const route = `/api/v1/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(activeSessionId)}/stream`;
        const url = new URL(route, wsOrigin);
        url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
        url.searchParams.set("take_lease", "true");
        url.searchParams.set("ticket", ticket);
        const ws = new WebSocket(url);
        socket.current = ws;
        ws.binaryType = "arraybuffer";
        ws.onopen = () => {
          setStatus("connected");
          terminal.focus();
          fit.fit();
          sendResize();
        };
        ws.onmessage = (event: MessageEvent<ArrayBuffer>) => {
          if (!(event.data instanceof ArrayBuffer)) return;
          const frame = new Uint8Array(event.data);
          if (frame.length < 1) return;
          if (frame[0] === 1 || frame[0] === 2) terminal.write(frame.subarray(1));
          if (frame[0] === 3) {
            try {
              const exit = JSON.parse(new TextDecoder().decode(frame.subarray(1))) as { exitCode?: number };
              toast.add({ title: `Shell exited with code ${exit.exitCode ?? "unknown"}`, type: "info" });
            } catch {
              toast.add({ title: "Shell exited", type: "info" });
            }
            setStatus("exited");
          }
        };
        ws.onerror = () => toast.add({ title: "Terminal connection failed", description: "Check the API's allowed origins and try again.", type: "error" });
        ws.onclose = () => {
          if (!disposed) setStatus((current) => current === "exited" ? current : "disconnected");
        };
      } catch (error) {
        if (!disposed) {
          setStatus("disconnected");
          toast.add({ title: "Could not connect to the terminal", description: error instanceof Error ? error.message : undefined, type: "error" });
        }
      }
    }
    void start();

    return () => {
      disposed = true;
      resizeObserver.disconnect();
      input.dispose();
      resized.dispose();
      socket.current?.close();
      socket.current = null;
      terminalRef.current = null;
      fitRef.current = null;
      terminal.dispose();
    };
  }, [attempt, enabled, name, sessionId, wsOrigin]);

  useEffect(() => {
    fontOptions.current = { size: fontSize, family: terminalFonts[font] };
    const terminal = terminalRef.current;
    if (!terminal) return;
    terminal.options.fontSize = fontSize;
    terminal.options.fontFamily = terminalFonts[font];
    fitRef.current?.fit();
  }, [font, fontSize]);

  useEffect(() => {
    const updateFullscreen = () => setFullscreen(document.fullscreenElement === frame.current);
    document.addEventListener("fullscreenchange", updateFullscreen);
    return () => document.removeEventListener("fullscreenchange", updateFullscreen);
  }, []);

  async function toggleFullscreen() {
    const element = frame.current;
    if (!element) return;
    try {
      if (document.fullscreenElement === element) await document.exitFullscreen();
      else await element.requestFullscreen();
    } catch {
      toast.add({ title: "Could not change full-screen mode", type: "error" });
    }
  }

  useEffect(() => {
    if (!host.current || !terminalRef.current) return;
    const styles = getComputedStyle(host.current);
    const background = styles.getPropertyValue("--background").trim();
    const foreground = styles.getPropertyValue("--foreground").trim();
    terminalRef.current.options.theme = { background, foreground, cursor: foreground };
    terminalRef.current.element?.querySelector<HTMLElement>(".xterm-viewport")?.style.setProperty("background-color", background, "important");
  }, [resolvedTheme, palette]);

  if (!enabled) return <Empty><EmptyHeader><EmptyTitle>Sandbox is not running</EmptyTitle><EmptyDescription>Resume it before opening a terminal.</EmptyDescription></EmptyHeader></Empty>;

  if (!sessionId) return <div className="flex min-h-0 flex-1 items-start justify-center pt-8">
    <Card className="w-full max-w-lg">
      <CardHeader>
        <CardTitle>Start terminal</CardTitle>
        <CardDescription>Opens an interactive shell in <code className="font-mono">{workingDir}</code>.</CardDescription>
      </CardHeader>
      <CardContent>
        <Field>
          <FieldLabel id="terminal-shell-label">Shell</FieldLabel>
          <ToggleGroup
            aria-labelledby="terminal-shell-label"
            variant="outline"
            spacing={0}
            value={[command]}
            onValueChange={(values) => { const next = values[0]; if (next) setCommand(next); }}
          >
            {shells.map((shell) => (
              <ToggleGroupItem key={shell.value} value={shell.value} className="font-mono">{shell.label}</ToggleGroupItem>
            ))}
          </ToggleGroup>
          <FieldDescription>Must exist in the image.</FieldDescription>
        </Field>
      </CardContent>
      <CardFooter className="justify-end">
        <Button disabled={starting} onClick={() => void startSession()}>
          {starting ? <Spinner data-icon="inline-start" /> : <TerminalWindow data-icon="inline-start" aria-hidden="true" />}
          {starting ? "Connecting…" : "Connect"}
        </Button>
      </CardFooter>
    </Card>
  </div>;

  return <div ref={frame} className={cn("flex min-h-0 flex-1 flex-col", fullscreen && "bg-background p-3")}>
    <Card className="flex min-h-0 flex-1 flex-col gap-0 py-0"><CardContent className="flex min-h-0 flex-1 flex-col px-0">
      <div className="flex flex-wrap items-center justify-between gap-3 px-3 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <StatusBadge status={status} label={status === "disconnected" ? "Connection lost" : undefined}/>
          <span className="truncate font-mono text-xs text-muted-foreground">{sessionId}</span>
        </div>
        <TooltipProvider>
          <div className="flex items-center gap-0.5">
            <Popover>
              <Tooltip>
                <TooltipTrigger render={<PopoverTrigger render={<Button size="icon-xs" variant="ghost" aria-label="Terminal settings"/>}/>}>
                  <SlidersHorizontal aria-hidden="true"/>
                </TooltipTrigger>
                <TooltipContent>Terminal settings</TooltipContent>
              </Tooltip>
              <PopoverContent align="end" className="w-60">
                <Field>
                  <FieldLabel htmlFor="terminal-font">Font family</FieldLabel>
                  <Select value={font} onValueChange={(value) => { if (value === "system" || value === "cascadia" || value === "menlo" || value === "courier") setFont(value); }}>
                    <SelectTrigger id="terminal-font" size="sm" className="w-full"><SelectValue style={{ fontFamily: terminalFonts[font] }}>{terminalFontLabels[font]}</SelectValue></SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="system"><span style={{ fontFamily: terminalFonts.system }}>{terminalFontLabels.system}</span></SelectItem>
                        <SelectItem value="cascadia"><span style={{ fontFamily: terminalFonts.cascadia }}>{terminalFontLabels.cascadia}</span></SelectItem>
                        <SelectItem value="menlo"><span style={{ fontFamily: terminalFonts.menlo }}>{terminalFontLabels.menlo}</span></SelectItem>
                        <SelectItem value="courier"><span style={{ fontFamily: terminalFonts.courier }}>{terminalFontLabels.courier}</span></SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field orientation="horizontal" className="justify-between">
                  <FieldLabel>Font size</FieldLabel>
                  <div className="flex items-center gap-1">
                    <Button size="icon-xs" variant="outline" aria-label="Decrease terminal font size" disabled={fontSize <= 10} onClick={() => setFontSize((size) => Math.max(10, size - 2))}><Minus aria-hidden="true"/></Button>
                    <span aria-live="polite" className="min-w-10 text-center font-mono text-xs tabular-nums">{fontSize}px</span>
                    <Button size="icon-xs" variant="outline" aria-label="Increase terminal font size" disabled={fontSize >= 24} onClick={() => setFontSize((size) => Math.min(24, size + 2))}><Plus aria-hidden="true"/></Button>
                  </div>
                </Field>
              </PopoverContent>
            </Popover>
            <ToolbarButton label="Change shell" onClick={() => router.push(`/sandboxes/${encodeURIComponent(name)}/terminal`)}><TerminalWindow aria-hidden="true"/></ToolbarButton>
            <ToolbarButton label="Reconnect" onClick={connect} disabled={status === "connecting"}><ArrowClockwise aria-hidden="true"/></ToolbarButton>
            <ToolbarButton label={fullscreen ? "Exit full screen" : "Enter full screen"} onClick={() => void toggleFullscreen()}>{fullscreen ? <ArrowsIn aria-hidden="true"/> : <ArrowsOut aria-hidden="true"/>}</ToolbarButton>
          </div>
        </TooltipProvider>
      </div>
      <Separator />
      <div ref={host} aria-label={`Terminal for ${name}`} className={cn(hostClassName, "w-full min-w-0 overflow-hidden bg-background font-mono")} />
    </CardContent></Card>
  </div>;
}
