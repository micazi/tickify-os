import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js";
import { notify } from "../notifications";
import { contentColor } from "./display";
import type { SystemInfo } from "@/domain/admin";
import { localizedError } from "../i18n";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import Copy from "lucide-solid/icons/copy";
import RotateCcw from "lucide-solid/icons/rotate-ccw";
import X from "lucide-solid/icons/x";
import type { Accessor } from "solid-js";
import { sectionClass, type AdminPanelProps } from "./types";

type LogoDraft = { file: File; preview: string } | { reset: true };
const logoModes = ["light", "dark"] as const;

function validHex(value: string, fallback: string): string {
  return /^#[0-9a-fA-F]{6}$/.test(value) ? value : fallback;
}

async function imageBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error("Could not read image"));
    reader.onload = () => resolve(String(reader.result).split(",")[1] ?? "");
    reader.readAsDataURL(file);
  });
}

type BrandingProps = Pick<AdminPanelProps, "account" | "appearance" | "services" | "onAppearance" | "t">;

export function createBrandingControls(props: BrandingProps, busy: Accessor<boolean>, perform: (action: () => Promise<void>) => Promise<void>, tab: Accessor<string>) {
  const [lightColor, setLightColor] = createSignal(props.appearance.light_primary);
  const [darkColor, setDarkColor] = createSignal(props.appearance.dark_primary);
  const [logoDrafts, setLogoDrafts] = createSignal<Partial<Record<"light" | "dark", LogoDraft>>>({});
  const [logoDecoding, setLogoDecoding] = createSignal<Partial<Record<"light" | "dark", boolean>>>({});
  const logoFileRefs: Partial<Record<"light" | "dark", HTMLInputElement>> = {};
  const logoSelectionIds: Record<"light" | "dark", number> = { light: 0, dark: 0 };
  const logoDecodeURLs: Record<"light" | "dark", string | undefined> = { light: undefined, dark: undefined };
  const logoDecodeImages: Record<"light" | "dark", HTMLImageElement | undefined> = { light: undefined, dark: undefined };
  onCleanup(() => {
    for (const mode of logoModes) {
      logoSelectionIds[mode]++;
      logoDecodeImages[mode]?.removeAttribute("src");
      if (logoDecodeURLs[mode]) URL.revokeObjectURL(logoDecodeURLs[mode]!);
    }
    for (const draft of Object.values(logoDrafts())) {
      if (draft && "preview" in draft) URL.revokeObjectURL(draft.preview);
    }
  });
  const savedLightColor = createMemo(() => props.appearance.light_primary);
  const savedDarkColor = createMemo(() => props.appearance.dark_primary);
  createEffect(() => setLightColor(savedLightColor()));
  createEffect(() => setDarkColor(savedDarkColor()));
  function saveColors(event: SubmitEvent) {
    event.preventDefault();
    void perform(async () => {
      const saved = await props.services.appearance.saveColors(lightColor(), darkColor());
      props.onAppearance(saved);
      notify.success(props.t("admin.colors_saved"));
    });
  }

  function discardLogoDraft(mode: "light" | "dark", restoreFocus = true) {
    const draft = logoDrafts()[mode];
    if (draft && "preview" in draft) URL.revokeObjectURL(draft.preview);
    logoSelectionIds[mode]++;
    logoDecodeImages[mode]?.removeAttribute("src");
    logoDecodeImages[mode] = undefined;
    if (logoDecodeURLs[mode]) URL.revokeObjectURL(logoDecodeURLs[mode]!);
    logoDecodeURLs[mode] = undefined;
    setLogoDecoding((current) => ({ ...current, [mode]: false }));
    setLogoDrafts((current) => ({ ...current, [mode]: undefined }));
    if (logoFileRefs[mode]) logoFileRefs[mode]!.value = "";
    if (restoreFocus) {
      requestAnimationFrame(() => {
        const next = document.getElementById(`admin-${mode}-logo-choose`)
          ?? document.getElementById(`admin-${mode}-logo-remove`);
        next?.focus();
      });
    }
  }

  function chooseLogo(mode: "light" | "dark", file?: File) {
    logoSelectionIds[mode]++;
    const selectionId = logoSelectionIds[mode];
    logoDecodeImages[mode]?.removeAttribute("src");
    logoDecodeImages[mode] = undefined;
    if (logoDecodeURLs[mode]) URL.revokeObjectURL(logoDecodeURLs[mode]!);
    logoDecodeURLs[mode] = undefined;
    setLogoDecoding((current) => ({ ...current, [mode]: false }));
    if (!file) return;
    if (file.size > 2 * 1024 * 1024 || !["image/png", "image/webp"].includes(file.type)) {
      notify.warning(props.t("admin.logo_help"), { id: "logo-validation" });
      return;
    }
    const preview = URL.createObjectURL(file);
    const image = new Image();
    logoDecodeURLs[mode] = preview;
    logoDecodeImages[mode] = image;
    setLogoDecoding((current) => ({ ...current, [mode]: true }));
    image.onload = () => {
      if (selectionId !== logoSelectionIds[mode]) return;
      logoDecodeImages[mode] = undefined;
      logoDecodeURLs[mode] = undefined;
      setLogoDecoding((current) => ({ ...current, [mode]: false }));
      if (image.naturalWidth < 1 || image.naturalHeight < 1 || image.naturalWidth > 2048 || image.naturalHeight > 2048 || image.naturalWidth * image.naturalHeight > 2_000_000) {
        URL.revokeObjectURL(preview);
        notify.warning(props.t("admin.logo_help"), { id: "logo-validation" });
        return;
      }
      const previous = logoDrafts()[mode];
      if (previous && "preview" in previous) URL.revokeObjectURL(previous.preview);
      setLogoDrafts((current) => ({ ...current, [mode]: { file, preview } }));
      if (tab() === "branding" && document.activeElement === document.body) {
        document.getElementById(`admin-${mode}-logo-remove`)?.focus();
      }
    };
    image.onerror = () => {
      if (selectionId !== logoSelectionIds[mode]) return;
      logoDecodeImages[mode] = undefined;
      logoDecodeURLs[mode] = undefined;
      URL.revokeObjectURL(preview);
      setLogoDecoding((current) => ({ ...current, [mode]: false }));
      notify.warning(props.t("admin.logo_help"), { id: "logo-validation" });
    };
    image.src = preview;
  }

  function stageLogoReset(mode: "light" | "dark") {
    discardLogoDraft(mode);
    setLogoDrafts((current) => ({ ...current, [mode]: { reset: true } }));
  }

  const canSaveLogos = () => !busy() && !logoModes.some((mode) => logoDecoding()[mode])
    && logoModes.some((mode) => logoDrafts()[mode]);

  function saveLogos() {
    if (!canSaveLogos()) return;
    const drafts = logoDrafts();
    void perform(async () => {
      const failures: string[] = [];
      for (const mode of logoModes) {
        const draft = drafts[mode];
        if (!draft) continue;
        try {
          const saved = "reset" in draft
            ? await props.services.appearance.resetLogo(mode)
            : await props.services.appearance.saveLogo(mode, draft.file.type, await imageBase64(draft.file));
          props.onAppearance(saved);
          if (logoDrafts()[mode] === draft) discardLogoDraft(mode, false);
        } catch (cause) {
          failures.push(`${props.t(`admin.${mode}_logo`)}: ${localizedError(props.account.language, cause)}`);
        }
      }
      if (failures.length) notify.error(failures.join(" · "));
      else notify.success(props.t("common.saved"));
    });
  }

  return {
    lightColor, setLightColor, darkColor, setDarkColor, logoDrafts,
    logoDecoding, logoFileRefs, saveColors, discardLogoDraft, chooseLogo,
    stageLogoReset, canSaveLogos, saveLogos,
  };
}

export function BrandingTab(props: Pick<BrandingProps, "appearance" | "t"> & { controls: ReturnType<typeof createBrandingControls>; busy: Accessor<boolean>; system: SystemInfo; copyText: (text: string) => Promise<unknown>; logoURL: BrandingProps["services"]["appearance"]["logoURL"] }) {
  const {
    lightColor, setLightColor, darkColor, setDarkColor, logoDrafts,
    logoDecoding, logoFileRefs, saveColors, discardLogoDraft, chooseLogo,
    stageLogoReset, canSaveLogos, saveLogos,
  } = props.controls;
  const { busy, copyText, logoURL } = props;
  return <>
      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("admin.appearance_title")}</h2>
        <p class="mt-1 text-sm tickify-muted">{props.t("admin.appearance_help")}</p>
        <form class="mt-5 grid gap-5 md:grid-cols-2" onSubmit={saveColors}>
          <Field><FieldLabel for="appearance-light-color">{props.t("admin.light_color")}</FieldLabel><div class="flex items-center gap-3"><span class="tickify-color-swatch" style={{ "background-color": validHex(lightColor(), props.appearance.light_primary) }}><input id="appearance-light-color" type="color" class="tickify-color-picker cursor-pointer" value={validHex(lightColor(), props.appearance.light_primary)} onInput={(event) => setLightColor(event.currentTarget.value.toUpperCase())} /></span><Input aria-label={props.t("admin.light_color")} class="w-32 font-mono" value={lightColor()} onInput={(event) => setLightColor(event.currentTarget.value)} pattern="#[0-9a-fA-F]{6}" /></div></Field>
          <Field><FieldLabel for="appearance-dark-color">{props.t("admin.dark_color")}</FieldLabel><div class="flex items-center gap-3"><span class="tickify-color-swatch" style={{ "background-color": validHex(darkColor(), props.appearance.dark_primary) }}><input id="appearance-dark-color" type="color" class="tickify-color-picker cursor-pointer" value={validHex(darkColor(), props.appearance.dark_primary)} onInput={(event) => setDarkColor(event.currentTarget.value.toUpperCase())} /></span><Input aria-label={props.t("admin.dark_color")} class="w-32 font-mono" value={darkColor()} onInput={(event) => setDarkColor(event.currentTarget.value)} pattern="#[0-9a-fA-F]{6}" /></div></Field>
          <div class="md:col-span-2"><Button type="submit" disabled={busy()}>{props.t("common.save")}</Button></div>
        </form>
        <h3 class="mt-8 font-display text-lg font-semibold">{props.t("admin.appearance_preview")}</h3>
        <div class="mt-3 grid gap-4 md:grid-cols-2">
          <For each={logoModes}>{(choice) => {
            const color = choice === "light" ? lightColor : darkColor;
            // The light/dark class scopes the real theme tokens, so the preview matches the live dashboard.
            return <div class={`${choice} rounded-xl border border-border bg-background p-5 text-foreground`} dir="ltr">
              <Show when={logoURL(choice, props.appearance.version)} keyed>{(src) => {
                const [failed, setFailed] = createSignal(false);
                return <Show when={!failed()} fallback={<span class="flex h-10 items-center font-display text-xl font-bold">{props.t("app.name")}</span>}>
                  <img src={src} alt={props.t("app.name")} class="h-10 max-w-full object-contain object-left" onError={() => setFailed(true)} />
                </Show>;
              }}</Show>
              <div class="mt-5 rounded-lg px-4 py-2 text-center font-semibold" style={{ background: color(), color: contentColor(color()) }}>{props.t("admin.appearance_preview")}</div>
            </div>;
          }}</For>
        </div>
      </Card>
      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("admin.light_logo")} / {props.t("admin.dark_logo")}</h2>
        <p class="mt-1 text-sm tickify-muted">{props.t("admin.logo_help")}</p>
        <div class="mt-5 grid gap-5 md:grid-cols-2">
          <For each={logoModes}>{(choice) => {
            const draft = () => logoDrafts()[choice];
            const preview = () => {
              const pending = draft();
              if (pending) return "preview" in pending ? pending.preview : undefined;
              const saved = choice === "light" ? props.appearance.light_logo : props.appearance.dark_logo;
              return saved ? logoURL(choice, props.appearance.version) : undefined;
            };
            const label = () => props.t(`admin.${choice}_logo`);
            return (
              <section class="tickify-logo-dropzone min-w-0" aria-label={label()}>
                <Input
                  ref={(element) => { logoFileRefs[choice] = element; }}
                  type="file"
                  accept="image/png,image/webp"
                  disabled={busy()}
                  tabIndex={-1}
                  hidden
                  aria-label={label()}
                  onChange={(event) => {
                    const control = event.currentTarget;
                    chooseLogo(choice, control.files?.[0]);
                    control.value = "";
                  }}
                />
                <Show when={preview()} fallback={
                  <div class="flex min-w-0 flex-col items-center gap-1 text-center">
                    <h3 class="font-semibold">{label()}</h3>
                    <Button
                      id={`admin-${choice}-logo-choose`}
                      type="button"
                      variant="ghost"
                      size="sm"
                      disabled={busy()}
                      aria-describedby={`admin-${choice}-logo-status`}
                      onClick={() => logoFileRefs[choice]?.click()}
                    >
                      {props.t("admin.choose_file")}
                    </Button>
                    <span id={`admin-${choice}-logo-status`} role="status" aria-live="polite" class="text-xs tickify-muted">
                      {logoDecoding()[choice] ? props.t("admin.logo_preview_loading") : props.t("admin.no_file_chosen")}
                    </span>
                    <Show when={draft()}>
                      <p class="text-xs tickify-muted">{props.t("admin.logo_reset_pending")}</p>
                      <Button type="button" variant="ghost" size="icon-sm" disabled={busy()}
                        aria-label={props.t("admin.logo_discard")} title={props.t("admin.logo_discard")}
                        onClick={() => discardLogoDraft(choice)}>
                        <X aria-hidden="true" class="size-4" />
                      </Button>
                    </Show>
                  </div>
                }>
                  {(src) => (
                    <div class="flex min-w-0 items-center justify-center gap-2">
                      <img src={src()} alt={label()} class="max-h-24 min-w-0 max-w-[min(70%,220px)] object-contain" />
                      <Button
                        id={`admin-${choice}-logo-remove`}
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        disabled={busy()}
                        aria-label={props.t(draft() ? "admin.logo_discard" : "admin.logo_reset")}
                        title={props.t(draft() ? "admin.logo_discard" : "admin.logo_reset")}
                        onClick={() => draft() ? discardLogoDraft(choice) : stageLogoReset(choice)}
                      >
                        <Show when={draft()} fallback={<RotateCcw aria-hidden="true" class="size-4" />}>
                          <X aria-hidden="true" class="size-4" />
                        </Show>
                      </Button>
                    </div>
                  )}
                </Show>
              </section>
            );
          }}</For>
        </div>
        <div class="flex justify-end">
          <Button type="button" disabled={!canSaveLogos()} onClick={saveLogos}>{props.t("admin.logo_save")}</Button>
        </div>
      </Card>
      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("admin.app_url")}</h2>
        <Field class="mt-4"><FieldLabel for="admin-app-url" class="sr-only">{props.t("admin.app_url")}</FieldLabel><div class="flex flex-wrap gap-2"><Input id="admin-app-url" class="min-w-52 flex-1 font-mono" dir="ltr" value={props.system.public_url} readOnly /><Button type="button" variant="outline" onClick={() => void copyText(props.system.public_url)}><Copy aria-hidden="true" class="size-4" />{props.t("common.copy")}</Button></div></Field>
        <p class="mt-2 text-sm tickify-muted">{props.t("admin.app_url_help")}</p>
      </Card>
  </>;
}
