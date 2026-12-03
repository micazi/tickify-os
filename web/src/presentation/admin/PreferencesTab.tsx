import { I18nProvider } from "@kobalte/core/i18n";
import { createEffect, createMemo, createSignal, For } from "solid-js";
import { notify } from "../notifications";
import type { ThemeMode } from "@/domain/admin";
import { formatSavedTimeZoneNow } from "./display";
import { languageLabel, languages, normalizeLanguage, type Language } from "../i18n";
import { LAYOUT_WIDTH_STEP, MAX_LAYOUT_WIDTH, MIN_LAYOUT_WIDTH } from "../shell/layout";
import { Slider } from "@/presentation/components/ui/slider";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/presentation/components/ui/select";
import type { Accessor } from "solid-js";
import { sectionClass, type AdminPanelProps } from "./types";

type PreferencesProps = Pick<AdminPanelProps, "account" | "services" | "onAccount" | "t">;

export function createPreferencesControls(props: PreferencesProps, perform: (action: () => Promise<void>) => Promise<void>) {
  const [language, setLanguage] = createSignal<Language>(normalizeLanguage(props.account.language));
  const [timeZone, setTimeZone] = createSignal(props.account.time_zone);
  const [mode, setMode] = createSignal<ThemeMode>(props.account.theme_mode);
  const [clockSnapshot, setClockSnapshot] = createSignal(new Date());
  createEffect(() => { setLanguage(normalizeLanguage(props.account.language)); setTimeZone(props.account.time_zone); setMode(props.account.theme_mode); });
  function savePreferences(languageValue: Language, modeValue: ThemeMode, zoneValue: string) {
    void perform(async () => {
      const saved = await props.services.account.savePreferences(languageValue, modeValue, zoneValue);
      setClockSnapshot(new Date());
      props.onAccount(saved);
      notify.success(props.t("common.saved"));
    });
  }

  return { language, setLanguage, timeZone, setTimeZone, mode, setMode, clockSnapshot, setClockSnapshot, savePreferences };
}

export function PreferencesTab(props: Pick<AdminPanelProps, "account" | "layoutWidth" | "onLayoutWidth" | "t"> & { controls: ReturnType<typeof createPreferencesControls>; busy: Accessor<boolean>; active: Accessor<boolean> }) {
  const { language, setLanguage, timeZone, setTimeZone, mode, setMode, clockSnapshot, setClockSnapshot, savePreferences } = props.controls;
  const { busy } = props;
  createEffect((wasActive: boolean | undefined) => {
    const isActive = props.active();
    if (isActive && !wasActive) setClockSnapshot(new Date());
    return isActive;
  });
  const savedTime = createMemo(() => formatSavedTimeZoneNow(props.account.time_zone, props.account.language, clockSnapshot()));
  const languageChoices = languages.map((code) => ({ value: code, label: languageLabel(code) }));
  return <>
      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("admin.language_title")}</h2>
        <div class="mt-5 space-y-4">
          <Field><FieldLabel>{props.t("admin.language")}</FieldLabel><Select options={languageChoices} optionValue="value" optionTextValue="label" value={languageChoices.find((choice) => choice.value === language())} onChange={(choice) => setLanguage(choice?.value ?? "en")} itemComponent={(item) => <SelectItem item={item.item}>{item.item.rawValue.label}</SelectItem>}><SelectTrigger class="w-full" aria-label={props.t("admin.language")}><SelectValue<(typeof languageChoices)[number]>>{(state) => state.selectedOption().label}</SelectValue></SelectTrigger><SelectContent /></Select></Field>
          <Field>
            <FieldLabel for="admin-time-zone">{props.t("admin.time_zone")}</FieldLabel>
            <Input id="admin-time-zone" value={timeZone()} onInput={(event) => setTimeZone(event.currentTarget.value)} placeholder="Africa/Cairo" required />
            <p class="text-xs tickify-muted">
              {savedTime().fallbackToUTC
                ? props.t("admin.time_zone_invalid_utc", { time: savedTime().time })
                : props.t("admin.time_zone_current", { time: savedTime().time })}
            </p>
          </Field>
          <Button type="button" disabled={busy()} onClick={() => savePreferences(language(), props.account.theme_mode, timeZone())}>{props.t("common.save")}</Button>
        </div>
      </Card>
      <Card class={sectionClass}>
        <h2 id="theme-mode-label" class="font-display text-xl font-bold">{props.t("admin.theme_mode")}</h2>
        <div role="group" aria-labelledby="theme-mode-label" class="mt-4 flex flex-wrap gap-2"><For each={["system", "light", "dark"] as const}>{(choice) =>
          <Button type="button" size="sm" aria-pressed={mode() === choice} disabled={busy()} variant={mode() === choice ? "default" : "outline"} onClick={() => { setMode(choice); savePreferences(props.account.language, choice, props.account.time_zone); }}>{props.t(`admin.theme_${choice}`)}</Button>
        }</For></div>
      </Card>
      <Card class={sectionClass}>
        <h2 id="layout-width-label" class="font-display text-xl font-bold">{props.t("admin.layout_width")}</h2>
        <p class="text-sm tickify-muted">
          {props.t("admin.layout_width_help", { width: props.layoutWidth })}
        </p>
        {/* Keep the numeric scale left to right so Kobalte's drag and keyboard directions agree. */}
        <I18nProvider locale="en">
          <Slider
            dir="ltr"
            class="tickify-width-slider"
            aria-labelledby="layout-width-label"
            value={[props.layoutWidth]}
            minValue={MIN_LAYOUT_WIDTH}
            maxValue={MAX_LAYOUT_WIDTH}
            step={LAYOUT_WIDTH_STEP}
            onChange={([width]) => props.onLayoutWidth(width)}
          />
        </I18nProvider>
      </Card>
  </>;
}
