"use client";

import { StatusBadge } from "@/components/status-badge";

import { useCallback, useEffect, useRef, useState } from "react";
import { useTheme } from "@teispace/next-themes";
import { ArrowsIn, ArrowsOut, Minus, Plus } from "@phosphor-icons/react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";

type TerminalStatus = "connecting" | "connected" | "disconnected" | "exited" | "unavailable";
const terminalFonts = {
  system: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
  menlo: "Menlo, Monaco, monospace",
  courier: '"Courier New", monospace',
} as const;

export function BrowserTerminal({ name, wsOrigin, enabled, hostClassName = "h-96", sessionId }: { name: string; wsOrigin: string; enabled: boolean; hostClassName?: string; sessionId?: string }) {
  const host = useRef<HTMLDivElement>(null);
  const frame = useRef<HTMLDivElement>(null);
  const socket = useRef<WebSocket | null>(null);
  const terminalRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const fontOptions = useRef<{ size: number; family: string }>({ size: 14, family: terminalFonts.system });
  const { resolvedTheme } = useTheme();
  const [status, setStatus] = useState<TerminalStatus>("connecting");
  const [message, setMessage] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [command, setCommand] = useState("/bin/sh");
  const [started, setStarted] = useState(Boolean(sessionId));
  const [fontSize, setFontSize] = useState(14);
  const [font, setFont] = useState<keyof typeof terminalFonts>("system");
  const [fullscreen, setFullscreen] = useState(false);
  const connect = useCallback(() => setAttempt((value) => value + 1), []);

  useEffect(() => {
    if (!enabled || !started || !host.current) return;

    let disposed = false;
    const styles = getComputedStyle(host.current);
    const foreground = styles.getPropertyValue("--foreground").trim();
    const terminal = new Terminal({ convertEol: true, cursorBlink: false, fontFamily: fontOptions.current.family, fontSize: fontOptions.current.size, letterSpacing: 0, lineHeight: 1.15, theme: { background: styles.getPropertyValue("--background").trim(), foreground, cursor: foreground } });
    terminalRef.current = terminal;
    const fit = new FitAddon();
    fitRef.current = fit;
    terminal.loadAddon(fit);
    terminal.open(host.current);
    terminal.element?.style.setProperty("padding", "8px 8px 20px");
    fit.fit();
    setStatus("connecting");
    setMessage("");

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
        const response = await fetch("/api/gateway/ws-tickets", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ purpose: sessionId ? "session-stream" : "pty", targetId: sessionId ? `${name}/${sessionId}|lease=1|mode=rw|follow=1` : name }),
        });
        if (!response.ok) throw new Error(`Could not start terminal (${response.status})`);
        const { ticket } = await response.json() as { ticket?: string };
        if (!ticket) throw new Error("The API did not return a terminal ticket");
        if (disposed) return;

        const route = sessionId ? `/api/v1/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(sessionId)}/stream` : `/api/v1/sandboxes/${encodeURIComponent(name)}/exec`;
        const url = new URL(route, wsOrigin);
        url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
        if (sessionId) url.searchParams.set("take_lease", "true");
        else {
          url.searchParams.set("tty", "true");
          url.searchParams.set("cmd", command);
        }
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
              setMessage(`Shell exited with code ${exit.exitCode ?? "unknown"}.`);
            } catch {
              setMessage("Shell exited.");
            }
            setStatus("exited");
          }
        };
        ws.onerror = () => setMessage("WebSocket connection failed. Check the API's allowed origins and try again.");
        ws.onclose = () => {
          if (!disposed) setStatus((current) => current === "exited" ? current : "disconnected");
        };
      } catch (error) {
        if (!disposed) {
          setStatus("disconnected");
          setMessage(error instanceof Error ? error.message : "Could not connect to the terminal.");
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
  }, [attempt, command, enabled, name, sessionId, started, wsOrigin]);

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
      setMessage("Could not change full-screen mode.");
    }
  }

  useEffect(() => {
    if (!host.current || !terminalRef.current) return;
    const styles = getComputedStyle(host.current);
    const foreground = styles.getPropertyValue("--foreground").trim();
    terminalRef.current.options.theme = { background: styles.getPropertyValue("--background").trim(), foreground, cursor: foreground };
  }, [resolvedTheme]);

  if (!enabled) return <Alert><AlertTitle>Sandbox is not running</AlertTitle><AlertDescription>Resume it before opening a terminal.</AlertDescription></Alert>;

  if (!started && !sessionId) return <div className="flex min-h-0 flex-1 items-start justify-center pt-8">
    <Card className="w-full max-w-lg">
      <CardHeader><CardTitle>Start terminal</CardTitle><CardDescription>Choose a shell available in this sandbox image.</CardDescription></CardHeader>
      <CardContent><Field><FieldLabel htmlFor="terminal-shell">Shell</FieldLabel><Select value={command} onValueChange={(value) => { if (value) setCommand(value); }}><SelectTrigger id="terminal-shell" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectItem value="/bin/sh">sh</SelectItem><SelectItem value="/bin/bash">bash</SelectItem><SelectItem value="/bin/ash">ash</SelectItem><SelectItem value="/bin/zsh">zsh</SelectItem></SelectContent></Select><FieldDescription>The selected shell must be installed in the container image.</FieldDescription></Field></CardContent>
      <CardFooter><Button onClick={() => setStarted(true)}>Connect</Button></CardFooter>
    </Card>
  </div>;

  return <div ref={frame} className={`flex min-h-0 flex-1 flex-col ${fullscreen ? "bg-background p-3" : ""}`}>
    <Card className="flex min-h-0 flex-1 flex-col"><CardContent className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3"><div className="flex items-center gap-2"><StatusBadge status={status}/><span className="font-mono text-xs text-muted-foreground">{sessionId ?? command}</span></div><div className="flex flex-wrap items-center gap-2">
        <Select value={font} onValueChange={(value) => { if (value === "system" || value === "menlo" || value === "courier") setFont(value); }}><SelectTrigger aria-label="Terminal font" className="w-36"><SelectValue/></SelectTrigger><SelectContent><SelectItem value="system">System mono</SelectItem><SelectItem value="menlo">Menlo</SelectItem><SelectItem value="courier">Courier New</SelectItem></SelectContent></Select>
        <div className="flex items-center gap-1"><Button size="icon-sm" variant="outline" aria-label="Decrease terminal font size" title="Decrease font size" disabled={fontSize <= 10} onClick={() => setFontSize((size) => Math.max(10, size - 2))}><Minus aria-hidden="true"/></Button><span aria-live="polite" className="min-w-9 text-center text-xs tabular-nums">{fontSize}px</span><Button size="icon-sm" variant="outline" aria-label="Increase terminal font size" title="Increase font size" disabled={fontSize >= 24} onClick={() => setFontSize((size) => Math.min(24, size + 2))}><Plus aria-hidden="true"/></Button></div>
        {!sessionId && <Button size="sm" variant="outline" onClick={() => { socket.current?.close(); setStarted(false); setMessage(""); }}>Change shell</Button>}<Button size="sm" variant="outline" onClick={connect} disabled={status === "connecting"}>Reconnect</Button><Button size="icon-sm" variant="outline" aria-label={fullscreen ? "Exit full screen" : "Enter full screen"} title={fullscreen ? "Exit full screen" : "Enter full screen"} onClick={() => void toggleFullscreen()}>{fullscreen ? <ArrowsIn aria-hidden="true"/> : <ArrowsOut aria-hidden="true"/>}</Button>
      </div></div>
      {message && <Alert variant={status === "connected" ? "default" : "destructive"}><AlertTitle>Terminal connection</AlertTitle><AlertDescription>{message}</AlertDescription></Alert>}
      <div ref={host} aria-label={`Terminal for ${name}`} className={`${hostClassName} w-full min-w-0 overflow-hidden bg-background font-mono`} />
    </CardContent></Card>
  </div>;
}
