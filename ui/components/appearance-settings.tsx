"use client";

import { useId, type ComponentType } from "react";
import { useTheme } from "@teispace/next-themes";
import { Desktop, Moon, Sun } from "@phosphor-icons/react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useHydrated } from "@/hooks/use-motion";
import { setAppearance, useAppearance } from "@/hooks/use-appearance";
import { preferences, type AppearanceOption, type Preference, type PreferenceName } from "@/lib/appearance";

const modes = [
  { id: "light", label: "Light", icon: Sun },
  { id: "dark", label: "Dark", icon: Moon },
  { id: "system", label: "System", icon: Desktop },
];

const checked = "has-data-checked:border-primary-text dark:has-data-checked:border-primary-text";

type PreviewProps = { preference: Preference; option: AppearanceOption };

// Each preview carries its own tokens, whichever option is active.
function StylePreview({ preference, option }: PreviewProps) {
  return (
    <span {...preference.scope(option.id)} aria-hidden="true" className="flex h-16 flex-col justify-center gap-1.5 rounded-lg border bg-background px-2.5">
      <span className="h-(--preview-control) rounded-(--preview-radius) border border-input bg-input/30" />
      <span className="flex items-center gap-1.5">
        <span className="h-(--preview-control) w-12 rounded-(--preview-radius) bg-primary" />
        <span className="h-(--preview-chip) w-8 rounded-(--radius-pill) bg-muted-foreground/30" />
      </span>
    </span>
  );
}

function ThemePreview({ preference, option }: PreviewProps) {
  return (
    <span {...preference.scope(option.id)} aria-hidden="true" className="flex h-12 overflow-hidden rounded-md border bg-background">
      <span className="w-1/4 border-r bg-sidebar" />
      <span className="flex flex-1 flex-col justify-center gap-1.5 px-2">
        <span className="h-1 w-3/4 rounded-(--radius-pill) bg-muted-foreground/50" />
        <span className="flex items-end gap-1.5">
          <span className="h-2.5 flex-1 rounded-sm bg-primary" />
          <span className="flex h-3.5 items-end gap-0.5 *:w-1 *:rounded-t-(--radius-bar) *:bg-chart-series">
            <span className="h-1/2" />
            <span className="h-full" />
            <span className="h-3/4" />
          </span>
        </span>
      </span>
    </span>
  );
}

const pickers: { name: PreferenceName; layout: string; Preview: ComponentType<PreviewProps> }[] = [
  { name: "style", layout: "grid-cols-2 @md/field-group:max-w-md", Preview: StylePreview },
  { name: "theme", layout: "grid-cols-2 @md/field-group:grid-cols-4", Preview: ThemePreview },
];

function PreferencePicker({ name, layout, Preview, hydrated }: (typeof pickers)[number] & { hydrated: boolean }) {
  const id = useId();
  const preference: Preference = preferences[name];
  const active = useAppearance(preference);
  return (
    <FieldSet>
      <FieldLegend variant="label" id={id}>{preference.label}</FieldLegend>
      <RadioGroup
        aria-labelledby={id}
        className={layout}
        value={hydrated ? active.id : ""}
        onValueChange={(value) => setAppearance(preference, value)}
      >
        {preference.options.map((option) => (
          <FieldLabel key={option.id} htmlFor={`${id}-${option.id}`} className={checked}>
            <Field>
              <Preview preference={preference} option={option} />
              <span className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 flex-col gap-0.5">
                  <FieldTitle>{option.label}</FieldTitle>
                  {option.description && <FieldDescription>{option.description}</FieldDescription>}
                </span>
                <RadioGroupItem id={`${id}-${option.id}`} value={option.id} aria-label={option.label} />
              </span>
            </Field>
          </FieldLabel>
        ))}
      </RadioGroup>
    </FieldSet>
  );
}

export function AppearanceSettings() {
  const { theme, setTheme } = useTheme();
  // Saved choices are unknown on the server, so nothing is marked until hydration.
  const hydrated = useHydrated();

  return (
    <Card id="appearance" className="scroll-mt-4">
      <CardHeader>
        <CardTitle>Appearance</CardTitle>
        <CardDescription>Saved in this browser.</CardDescription>
      </CardHeader>
      <CardContent>
        <FieldGroup>
          <FieldSet>
            <FieldLegend variant="label">Mode</FieldLegend>
            <ToggleGroup
              aria-label="Mode"
              variant="outline"
              spacing={0}
              value={hydrated && theme ? [theme] : []}
              onValueChange={([next]) => { if (next) setTheme(next); }}
            >
              {modes.map((mode) => (
                <ToggleGroupItem key={mode.id} value={mode.id} className="text-muted-foreground aria-pressed:bg-primary/10 aria-pressed:text-primary">
                  <mode.icon data-icon="inline-start" aria-hidden="true" />
                  {mode.label}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </FieldSet>
          {pickers.map((picker) => <PreferencePicker key={picker.name} {...picker} hydrated={hydrated} />)}
        </FieldGroup>
      </CardContent>
    </Card>
  );
}
