"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useTheme } from "@teispace/next-themes";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";

type TerminalStatus = "connecting" | "connected" | "disconnected" | "exited" | "unavailable";

export function BrowserTerminal({ name, wsOrigin, enabled, hostClassName = "h-96", sessionId }: { name: string; wsOrigin: string; enabled: boolean; hostClassName?: string; sessionId?: string }) {
  const host = useRef<HTMLDivElement>(null);
  const socket = useRef<WebSocket | null>(null);
  const terminalRef = useRef<Terminal | null>(null);
  const { resolvedTheme } = useTheme();
  const [status, setStatus] = useState<TerminalStatus>("connecting");
  const [message, setMessage] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [command, setCommand] = useState("/bin/sh");
  const [started, setStarted] = useState(Boolean(sessionId));
  const connect = useCallback(() => setAttempt((value) => value + 1), []);

  useEffect(() => {
    if (!enabled || !started || !host.current) return;

    let disposed = false;
    const styles = getComputedStyle(host.current);
    const foreground = styles.getPropertyValue("--foreground").trim();
    const terminal = new Terminal({ convertEol: true, cursorBlink: false, fontFamily: styles.fontFamily, fontSize: 14, letterSpacing: 0, lineHeight: 1.15, theme: { background: styles.getPropertyValue("--background").trim(), foreground, cursor: foreground } });
    terminalRef.current = terminal;
    const fit = new FitAddon();
    terminal.loadAddon(fit);
    terminal.open(host.current);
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
      terminal.dispose();
    };
  }, [attempt, command, enabled, name, sessionId, started, wsOrigin]);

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
      <CardContent><Field><FieldLabel htmlFor="terminal-shell">Shell</FieldLabel><Select value={command} onValueChange={(value) => { if (value) setCommand(value); }}><SelectTrigger id="terminal-shell" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectItem value="/bin/sh">sh · /bin/sh</SelectItem><SelectItem value="/bin/bash">bash · /bin/bash</SelectItem><SelectItem value="/bin/ash">ash · /bin/ash</SelectItem><SelectItem value="/bin/zsh">zsh · /bin/zsh</SelectItem></SelectContent></Select><FieldDescription>The selected shell must be installed in the container image.</FieldDescription></Field></CardContent>
      <CardFooter><Button onClick={() => setStarted(true)}>Connect</Button></CardFooter>
    </Card>
  </div>;

  return <div className="flex min-h-0 flex-1 flex-col">
    <Card className="flex min-h-0 flex-1 flex-col"><CardContent className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3"><div className="flex items-center gap-2"><Badge variant={status === "connected" ? "secondary" : "outline"}>{status}</Badge><span className="font-mono text-xs text-muted-foreground">{sessionId ?? command}</span></div><div className="flex gap-2">{!sessionId && <Button size="sm" variant="outline" onClick={() => { socket.current?.close(); setStarted(false); setMessage(""); }}>Change shell</Button>}<Button size="sm" variant="outline" onClick={connect} disabled={status === "connecting"}>Reconnect</Button></div></div>
      {message && <Alert variant={status === "connected" ? "default" : "destructive"}><AlertTitle>Terminal connection</AlertTitle><AlertDescription>{message}</AlertDescription></Alert>}
      <div ref={host} aria-label={`Terminal for ${name}`} className={`${hostClassName} w-full min-w-0 overflow-hidden bg-background p-2 font-mono`} />
    </CardContent></Card>
  </div>;
}
