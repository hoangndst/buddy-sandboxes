"use client";
import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";
export {
  InputGroup as PromptInputBody,
  InputGroupTextarea as PromptInputTextarea,
  InputGroupAddon as PromptInputActions,
  InputGroupButton as PromptInputButton,
} from "@/components/ui/input-group";
export function PromptInput({ className, ...props }: ComponentProps<"form">) {
  return <form className={cn("w-full", className)} {...props} />;
}
