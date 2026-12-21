"use client";
import { CaretDownIcon } from "@phosphor-icons/react";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
} from "@/components/ui/dropdown-menu";
import { InputGroupButton } from "@/components/ui/input-group";
export type ModelOption = { value: string; label: string };
export function ModelSelector({
  models,
  value,
  onValueChange,
  disabled,
  efforts,
  effort,
  onEffortChange,
}: {
  models: ModelOption[];
  value: string;
  onValueChange: (value: string) => void;
  disabled?: boolean;
  efforts?: ModelOption[];
  effort?: string;
  onEffortChange?: (value: string) => void;
}) {
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <InputGroupButton
              size="sm"
              disabled={disabled || !models.length}
              aria-label="Model"
            />
          }
        >
          {models.find((m) => m.value === value)?.label || "Model"}
          <CaretDownIcon data-icon="inline-end" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          <DropdownMenuRadioGroup value={value} onValueChange={onValueChange}>
            <DropdownMenuGroup>
              <DropdownMenuLabel>Model</DropdownMenuLabel>
              {models.map((model) => (
                <DropdownMenuRadioItem
                  key={model.value}
                  value={model.value}
                  closeOnClick
                >
                  {model.label}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuGroup>
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      {efforts?.length && onEffortChange ? (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <InputGroupButton
                size="sm"
                disabled={disabled}
                aria-label="Reasoning effort"
              />
            }
          >
            {efforts.find((e) => e.value === effort)?.label ||
              "Reasoning effort"}
            <CaretDownIcon data-icon="inline-end" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            <DropdownMenuRadioGroup
              value={effort}
              onValueChange={onEffortChange}
            >
              <DropdownMenuGroup>
                <DropdownMenuLabel>Reasoning effort</DropdownMenuLabel>
                {efforts.map((option) => (
                  <DropdownMenuRadioItem
                    key={option.value}
                    value={option.value}
                    closeOnClick
                  >
                    {option.label}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuGroup>
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </>
  );
}
