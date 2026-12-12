import { createSignal, For, onMount, Show } from "solid-js";
import BellRing from "lucide-solid/icons/bell-ring";
import Lock from "lucide-solid/icons/lock";
import PlugZap from "lucide-solid/icons/plug-zap";
import { PUSH_RELAY_SIGNUP_URL, type PushRelayStatus } from "../../domain/push";
import { localizedError } from "../i18n";
import { notify } from "../notifications";
import { PasswordField } from "../components/PasswordField";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/presentation/components/ui/alert-dialog";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { pushSummary, relayKeyLooksValid } from "./push-display";
import { sectionClass, type AdminPanelProps } from "./types";

type PushTabProps = Pick<AdminPanelProps, "services" | "t"> & { language: string };

export function PushTab(props: PushTabProps) {
  const [status, setStatus] = createSignal<PushRelayStatus>();
  const [loadError, setLoadError] = createSignal("");
  const [key, setKey] = createSignal("");
  const [busy, setBusy] = createSignal(false);

  async function load() {
    setLoadError("");
    try { setStatus(await props.services.push.status()); }
    catch (cause) { setLoadError(localizedError(props.language, cause)); }
  }
  onMount(() => void load());

  async function run(action: () => Promise<PushRelayStatus | void>, success?: string) {
    if (busy()) return;
    setBusy(true);
    try {
      const next = await action();
      if (next) setStatus(next); else await load();
      if (success) notify.success(success);
    } catch (cause) {
      notify.error(localizedError(props.language, cause));
    } finally {
      setBusy(false);
    }
  }

  function saveKey(event: SubmitEvent) {
    event.preventDefault();
    if (!relayKeyLooksValid(key())) return;
    void run(async () => {
      const next = await props.services.push.saveKey(key().trim());
      setKey("");
      return next;
    });
  }

  const summary = () => {
    const current = status();
    return current ? pushSummary(current) : undefined;
  };

  return (
    <div class="tickify-admin-stack">
      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("push.title")}</h2>
        <p class="mt-1 text-sm tickify-muted">{props.t("push.help")}</p>
        <Show when={!status()?.configured}>
          <p class="text-xs tickify-muted">
              {props.t("push.get_key_lead")}{""}
              <Button as="a" variant="link" class="h-auto p-0 text-xs" href={PUSH_RELAY_SIGNUP_URL} target="_blank" rel="noopener noreferrer">
                {props.t("push.get_key_link")}
              </Button>{" "}
              <br></br>
              {props.t("push.get_key_plan")}
          </p>
        </Show>

        <Show when={loadError()}>
          <Alert variant="destructive" class="mt-5">
            <AlertDescription class="flex flex-wrap items-center justify-between gap-2">
              <span>{loadError()}</span>
              <Button type="button" variant="outline" size="sm" onClick={() => void load()}>{props.t("feed.retry")}</Button>
            </AlertDescription>
          </Alert>
        </Show>

        <Show when={summary()}>{(view) => (
          
          <div class="mt-5 space-y-5">
          
            <Alert variant={view().tone === "error" ? "destructive" : "default"} role="status">
              <Show when={view().tone === "off"} fallback={<Lock aria-hidden="true" class="size-4" />}>
                <BellRing aria-hidden="true" class="size-4" />
              </Show>
              <AlertDescription class="space-y-1">
                <p class="font-medium text-foreground">{props.t(view().headline.key, view().headline.values)}</p>
                <For each={view().notes}>{(note) => <p>{props.t(note.key, note.values)}</p>}</For>
                <Show when={view().usage}>{(usage) => <p class="text-xs">{props.t(usage().key, usage().values)}</p>}</Show>
              </AlertDescription>
            </Alert>
            

            <Show when={status()?.configured}>
              <dl class="tickify-about-facts">
                <dt>{props.t("push.saved_key")}</dt>
                <dd class="font-mono" dir="ltr">{status()?.key_prefix}…</dd>
                <Show when={status()?.check?.key_name}>
                  <dt>{props.t("push.key_name")}</dt>
                  <dd>{status()?.check?.key_name}</dd>
                </Show>
                <dt>{props.t("push.relay")}</dt>
                <dd class="font-mono" dir="ltr">{status()?.relay_url}</dd>
              </dl>
            </Show>

            <form class="space-y-3" onSubmit={saveKey}>
              <PasswordField
                id="push-relay-key"
                label={status()?.configured ? props.t("push.replace_key") : props.t("push.key_label")}
                showLabel={props.t("app.show_password")}
                hideLabel={props.t("app.hide_password")}
                value={key()}
                onInput={setKey}
                autocomplete="off"
                disabled={busy()}
              />
              <p class="text-xs tickify-muted">{props.t("push.key_help")}</p>
          
              <div class="flex flex-wrap items-center gap-2">
                <Button type="submit" disabled={busy() || !relayKeyLooksValid(key())}>
                  {props.t("push.save_and_test")}
                </Button>
                <Show when={status()?.configured}>
                  <Button type="button" variant="outline" disabled={busy()} onClick={() => void run(() => props.services.push.test())}>
                    <PlugZap aria-hidden="true" class="size-4" />
                    {props.t("push.test")}
                  </Button>
                  <AlertDialog>
                    <AlertDialogTrigger as={Button} type="button" variant="ghost" class="text-destructive" disabled={busy()}>
                      {props.t("push.remove")}
                    </AlertDialogTrigger>
                    <AlertDialogContent>
                      <AlertDialogHeader>
                        <AlertDialogTitle>{props.t("push.remove_title")}</AlertDialogTitle>
                        <AlertDialogDescription>{props.t("push.remove_confirm")}</AlertDialogDescription>
                      </AlertDialogHeader>
                      <AlertDialogFooter>
                        <AlertDialogCancel>{props.t("common.cancel")}</AlertDialogCancel>
                        <AlertDialogAction variant="destructive" class="tickify-danger" onClick={() => void run(() => props.services.push.removeKey(), props.t("push.removed"))}>
                          {props.t("push.remove")}
                        </AlertDialogAction>
                      </AlertDialogFooter>
                    </AlertDialogContent>
                  </AlertDialog>
                </Show>
              </div>
            </form>
          </div>
        )}</Show>
      </Card>
    </div>
  );
}
