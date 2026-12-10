"use client";

import { useEffect, useRef } from "react";
import { toast } from "@/components/ui/toast";

export function ToastOnMount({ title, description }: { title: string; description?: string }) {
  const shown = useRef(false);
  useEffect(() => {
    if (shown.current) return;
    shown.current = true;
    toast.add({ title, description, type: "error" });
  }, [description, title]);
  return null;
}
