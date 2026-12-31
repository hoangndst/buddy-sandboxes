"use client";

import { useEffect, useRef, useState } from "react";
import { motionAllowed } from "@/hooks/use-motion";
import type { BuddyMood } from "@/lib/buddy-mood";
import { cn } from "@/lib/utils";

const ink = "#100d0d";
const coat = "#ffad65";
const cream = "#fbf0e5";
const pink = "#fa9da8";
const scarf = "#8050bf";

const line = { fill: "none", stroke: ink, strokeLinecap: "round", strokeLinejoin: "round" } as const;

type Eyes = "open" | "half" | "closed" | "smile";
type Mouth = "open" | "pant" | "rest" | "frown" | "wavy" | "small";

const faces: Record<BuddyMood, { eyes: Eyes; mouth: Mouth; brows?: "worried" | "focused" | "raised" }> = {
  idle: { eyes: "open", mouth: "open" },
  happy: { eyes: "smile", mouth: "pant" },
  working: { eyes: "half", mouth: "rest", brows: "focused" },
  busy: { eyes: "open", mouth: "pant", brows: "focused" },
  waiting: { eyes: "open", mouth: "small", brows: "raised" },
  sleeping: { eyes: "closed", mouth: "rest" },
  worried: { eyes: "open", mouth: "frown", brows: "worried" },
  lost: { eyes: "open", mouth: "wavy", brows: "worried" },
};

function EyePair({ kind }: { kind: Eyes }) {
  if (kind === "closed") return <g {...line} strokeWidth={9}><path d="M306 282q36 27 72 0" /><path d="M472 272q34 26 68 0" /></g>;
  if (kind === "smile") return <g {...line} strokeWidth={10}><path d="M304 292q38-46 76 0" /><path d="M470 282q36-44 72 0" /></g>;
  return (
    <>
      <g className="buddy-eyes">
        <g className="buddy-gaze">
          <circle cx="342" cy="280" r="41" fill={ink} />
          <circle cx="506" cy="270" r="38" fill={ink} />
          <g className="buddy-glint" fill="#fff">
            <circle cx="355" cy="264" r="12" />
            <circle cx="334" cy="293" r="5" />
            <circle cx="513" cy="254" r="11" />
            <circle cx="497" cy="281" r="5" />
          </g>
        </g>
      </g>
      {kind === "half" && (
        <g>
          <path d="M296 236h92v30q-46-14-92 6z" fill={coat} />
          <path d="M464 228h86v32q-44-16-86-2z" fill={coat} />
          <g {...line} strokeWidth={8}><path d="M300 271q42-20 84-5" /><path d="M467 257q40-12 78 3" /></g>
        </g>
      )}
    </>
  );
}

function MouthShape({ kind }: { kind: Mouth }) {
  const lip = <path {...line} strokeWidth={8} d="M394 313c6 16 34 17 44-5c8 22 34 20 40 2" />;
  switch (kind) {
    case "open":
    case "pant":
      return (
        <>
          <path fill={ink} d="M400 320c3 36 18 56 35 56s31-18 34-56c-14 8-24 3-31-6c-8 11-24 15-38 6z" />
          {kind === "open" ? (
            <path fill={pink} d="M411 346c6-18 40-20 46-1c-2 16-12 24-23 24s-20-8-23-23z" />
          ) : (
            <path className="buddy-tongue" fill={pink} stroke={ink} strokeWidth={7} d="M413 344c6-14 38-15 45 0c4 26 2 54-20 55c-23 1-28-28-25-55z" />
          )}
          {lip}
        </>
      );
    case "frown":
      return <path {...line} strokeWidth={9} d="M406 352q30-30 62-2" />;
    case "wavy":
      return <path {...line} strokeWidth={9} d="M402 342q12-16 24 0t24 0t24-2" />;
    case "small":
      return <ellipse cx="437" cy="338" rx="11" ry="13" fill={ink} />;
    default:
      return lip;
  }
}

function Brows({ kind }: { kind?: "worried" | "focused" | "raised" }) {
  if (!kind) return null;
  const d = { worried: ["M296 226q24-22 52-24", "M484 208q26-6 46 12"], focused: ["M300 222q30-10 62 6", "M478 226q26-14 52-6"], raised: ["M304 214q30-22 62-8", "M476 212q26-16 52-2"] }[kind];
  return <g className="buddy-brows" {...line} strokeWidth={10}>{d.map((path) => <path key={path} d={path} />)}</g>;
}

function Extras({ mood, compact }: { mood: BuddyMood; compact: boolean }) {
  const text = { fill: "currentColor", fontFamily: "var(--font-sans)", fontWeight: 700 } as const;
  // The small logo has no room beside the head, so its marks sit over the right ear.
  if (compact) {
    if (mood === "sleeping") return <text className="buddy-zzz-one" {...text} stroke={ink} strokeWidth={10} paintOrder="stroke" fill={cream} x="540" y="150" fontSize="150">z</text>;
    if (mood === "worried") return <path className="buddy-sweat" d="M590 150c26 38 38 58 38 80a38 38 0 0 1-76 0c0-22 12-42 38-80z" fill="#7cc4f5" stroke={ink} strokeWidth={10} />;
    return null;
  }
  switch (mood) {
    case "sleeping":
      return <g className="buddy-zzz" {...text}><text x="592" y="190" fontSize="64">z</text><text x="636" y="132" fontSize="48">z</text><text x="670" y="86" fontSize="36">z</text></g>;
    case "worried":
      return <path className="buddy-sweat" d="M604 178c16 24 24 36 24 50a24 24 0 0 1-48 0c0-14 8-26 24-50z" fill="#7cc4f5" stroke={ink} strokeWidth={7} />;
    case "lost":
      return <text className="buddy-ask" {...text} x="612" y="170" fontSize="130">?</text>;
    case "happy":
      return <g className="buddy-spark" stroke={coat} strokeWidth={12} strokeLinecap="round"><path d="M628 120l22-22" /><path d="M640 168h32" /><path d="M592 78l6-30" /></g>;
    default:
      return null;
  }
}

function Body({ mood }: { mood: BuddyMood }) {
  const typing = mood === "working" || mood === "busy";
  return (
    <>
      <g className="buddy-figure">
      <g className="buddy-tail-pose"><g className="buddy-tail">
        <path d="M250 440c-14-48-78-74-106-28c-42-2-62 44-32 78c-10 42 26 72 62 66z" fill={cream} stroke={ink} strokeWidth={9} strokeLinejoin="round" />
        <path d="M232 436c-24-26-60-14-62 16c-30 4-36 34-22 52c6 12 14 18 24 22z" fill={coat} />
      </g></g>
      <path d="M275 440C205 470 160 530 163 605c1 35 15 53 49 53c32 0 46-18 46-46c12 8 24 16 37 18c5 32 27 48 55 48c35 0 52-23 52-56c16-4 28-10 38-18c2 36 25 58 60 58s53-17 50-42c-5-30-20-40-22-78c20 3 22-32 2-72z" fill={coat} stroke={ink} strokeWidth={9} strokeLinejoin="round" />
      <path d="M346 520c-6 28 18 54 54 56c40 2 92-16 92-60z" fill={cream} />
      <path d="M168 582c24 10 50 12 74 8c10 10 14 14 12 26c-2 24-14 37-42 37c-30 0-44-16-44-48z" fill={cream} />
      <path d="M299 622c24-24 70-28 98-12c4 40-14 63-47 63c-26 0-47-16-51-51z" fill={cream} />
      <path d="M444 604c24-14 54-22 84-18c10 14 18 24 17 36c2 22-14 35-45 35c-32 0-54-18-56-53z" fill={cream} />
      <g {...line} strokeWidth={8}>
        <path d="M278 556c2 26 6 52 17 70" /><path d="M389 576c6 16 12 32 13 46" /><path d="M471 576c-8 16-20 24-32 30" />
        <path d="M204 632v18" /><path d="M226 630v18" /><path d="M342 650v20" /><path d="M366 648v20" /><path d="M504 636v18" /><path d="M526 630v18" />
      </g>
      {typing && (
        <g>
          <g className="buddy-paw"><ellipse cx="318" cy="566" rx="34" ry="24" fill={cream} stroke={ink} strokeWidth={8} /></g>
          <g className="buddy-paw buddy-paw-2"><ellipse cx="506" cy="562" rx="34" ry="24" fill={cream} stroke={ink} strokeWidth={8} /></g>
          <path d="M278 566h272l18 106H260z" fill="#d6d8de" stroke={ink} strokeWidth={9} strokeLinejoin="round" />
          <path d="M238 672h352v14q0 8-8 8H246q-8 0-8-8z" fill="#aeb2bb" stroke={ink} strokeWidth={9} strokeLinejoin="round" />
          <circle cx="414" cy="620" r="13" fill={ink} opacity=".28" />
        </g>
      )}
      </g>
    </>
  );
}

function Scarf() {
  return (
    <g>
      <path d="M240 446c-2-16 14-28 34-28l4 26c-16 0-22 8-38 2z" fill={scarf} stroke={ink} strokeWidth={9} strokeLinejoin="round" />
      <path d="M276 418c60 26 210 26 266-10c8 24 4 40-8 48c4 22-10 28-26 30l-70 78c-6 6-14 6-20 2c-52-26-108-72-140-122c-6-10-6-18-2-26z" fill={scarf} stroke={ink} strokeWidth={9} strokeLinejoin="round" />
      <path d="M400 462l25 21l-25 22" fill="none" stroke="#fff" strokeWidth={15} strokeLinecap="round" strokeLinejoin="round" />
      <path className="buddy-cursor" d="M443 502h29" stroke="#fff" strokeWidth={15} strokeLinecap="round" />
    </g>
  );
}

function Head({ mood }: { mood: BuddyMood }) {
  const face = faces[mood];
  return (
    <g className="buddy-head-pose"><g className="buddy-head">
      <g className="buddy-ear buddy-ear-left"><g className="buddy-ear-move">
        <path d="M242 282C188 228 158 140 170 86c8-42 44-54 84-34c46 22 82 66 104 104z" fill={coat} stroke={ink} strokeWidth={9} strokeLinejoin="round" />
        <path d="M238 238c-26-33-38-98-28-128c6-22 30-20 52-6c28 18 46 46 54 64c-31 12-61 42-78 70z" fill={pink} stroke={ink} strokeWidth={8} strokeLinejoin="round" />
      </g></g>
      <g className="buddy-ear buddy-ear-right"><g className="buddy-ear-move">
        <path d="M410 150c20-55 60-116 110-125c45-7 68 45 68 105c0 50-13 95-28 126z" fill={coat} stroke={ink} strokeWidth={9} strokeLinejoin="round" />
        <path d="M462 152c13-32 33-67 58-75c25-2 35 33 33 68c-1 30-6 50-13 65c-20-30-45-45-78-58z" fill={pink} stroke={ink} strokeWidth={8} strokeLinejoin="round" />
      </g></g>
      <path d="M228 298C235 205 295 148 390 143c92-3 155 47 176 135c24 2 40 24 36 46c-2 8-8 11-12 12c8 24 2 56-30 61c-12 28-80 41-140 41c-70 0-130-13-148-34c-24 8-46-12-38-40c-26 2-42-22-32-42c6-14 16-18 26-24z" fill={cream} />
      <path d="M229 303C235 205 295 148 384 144c20 26 28 62 18 101c-6 25-22 45-50 60c-42 10-90-12-123-2z" fill={coat} />
      <path d="M418 143c76 0 128 52 148 135c-26 14-66 12-96-16c-20-24-28-80-52-119z" fill={coat} />
      <path {...line} strokeWidth={9} d="M228 298C235 205 295 148 390 143c92-3 155 47 176 135c24 2 40 24 36 46c-2 8-8 11-12 12c8 24 2 56-30 61c-12 28-80 41-140 41c-70 0-130-13-148-34c-24 8-46-12-38-40c-26 2-42-22-32-42c6-14 16-18 26-24z" />
      <ellipse className="buddy-cheek" cx="306" cy="335" rx="30" ry="22" fill={pink} />
      <ellipse className="buddy-cheek" cx="535" cy="318" rx="24" ry="20" fill={pink} />
      <g key={`eyes-${face.eyes}`} className="buddy-face"><EyePair kind={face.eyes} /></g>
      <Brows kind={face.brows} />
      <path d="M419 288c0-12 10-15 20-15s20 3 20 14c0 10-12 18-20 18s-20-7-20-17z" fill={ink} />
      <g key={`mouth-${face.mouth}`} className="buddy-face"><MouthShape kind={face.mouth} /></g>
    </g></g>
  );
}

// Buddy, the console mascot. Its mood reflects workspace state.
export function Buddy({
  mood,
  crop = "full",
  label,
  interactive = false,
  className,
}: {
  mood: BuddyMood;
  crop?: "full" | "head";
  label?: string;
  // Eyes follow the pointer, and a click makes Buddy happy for a moment.
  interactive?: boolean;
  className?: string;
}) {
  const ref = useRef<SVGSVGElement>(null);
  const [pets, setPets] = useState(0);
  const shown = pets ? "happy" : mood;
  const compact = crop === "head";

  useEffect(() => {
    if (!pets) return;
    const timer = window.setTimeout(() => setPets(0), 1800);
    return () => window.clearTimeout(timer);
  }, [pets]);

  useEffect(() => {
    const svg = ref.current;
    if (!interactive || !svg) return;
    let frame = 0;
    const look = (event: PointerEvent) => {
      if (frame || event.pointerType === "touch" || !motionAllowed()) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        const box = svg.getBoundingClientRect();
        if (!box.width) return;
        const x = event.clientX - (box.left + box.width / 2);
        const y = event.clientY - (box.top + box.height * 0.4);
        const reach = Math.max(Math.hypot(x, y), 1);
        const pull = Math.min(reach / 200, 1) * 11;
        svg.style.setProperty("--gaze-x", `${((x / reach) * pull).toFixed(1)}px`);
        svg.style.setProperty("--gaze-y", `${((y / reach) * pull * 0.8).toFixed(1)}px`);
        svg.style.setProperty("--lean", `${((x / reach) * (pull / 11) * 2.5).toFixed(2)}deg`);
      });
    };
    const rest = () => {
      cancelAnimationFrame(frame);
      frame = 0;
      for (const name of ["--gaze-x", "--gaze-y", "--lean"]) svg.style.removeProperty(name);
    };
    window.addEventListener("pointermove", look, { passive: true });
    document.documentElement.addEventListener("pointerleave", rest);
    return () => {
      window.removeEventListener("pointermove", look);
      document.documentElement.removeEventListener("pointerleave", rest);
      rest();
    };
  }, [interactive]);

  return (
    <svg
      ref={ref}
      viewBox={compact ? "150 10 480 450" : "70 0 660 710"}
      data-mood={shown}
      data-crop={crop}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      onClick={interactive ? () => setPets((value) => value + 1) : undefined}
      className={cn("buddy shrink-0 overflow-visible text-muted-foreground select-none", className)}
    >
      {!compact && <ellipse className="buddy-shadow" cx="376" cy={shown === "working" || shown === "busy" ? 692 : 674} rx="222" ry="15" fill="#000" opacity=".2" />}
      <g className="buddy-all">
        {!compact && <Body mood={shown} />}
        {!compact && <Scarf />}
        <g className="buddy-lean"><Head mood={shown} /></g>
      </g>
      <Extras mood={shown} compact={compact} />
    </svg>
  );
}
