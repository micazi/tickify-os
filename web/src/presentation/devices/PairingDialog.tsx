import { For, Show } from "solid-js";
import { PasswordField } from "../components/PasswordField";
import { countdownTone, formatCountdown, pairingCodeGroups } from "./pairing-display";
import { Button } from "@/presentation/components/ui/button";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/presentation/components/ui/dialog";
import { Spinner } from "@/presentation/components/ui/spinner";
import CircleCheck from "lucide-solid/icons/circle-check";
import Clock from "lucide-solid/icons/clock";
import Copy from "lucide-solid/icons/copy";
import Link2 from "lucide-solid/icons/link-2";
import QrCode from "lucide-solid/icons/qr-code";
import TriangleAlert from "lucide-solid/icons/triangle-exclamation-point";
import { type createDeviceController, type DeviceProps } from "./device-controller";

export function PairingDialog(props: Pick<DeviceProps, "t" | "publicURL"> & { controller: ReturnType<typeof createDeviceController> }) {
  const {
    pairingURI, pairOpen, pairPhase, confirmPassword, setConfirmPassword,
    pairSubmitting, pairError, pairing, pairedDevice, qrImage,
    secondsLeft, copyText, pairingServerURL, loopbackServerURL, pairingBlocked,
    closePairDialog, submitPasswordForPairing,
  } = props.controller;
  const passwordForm = (submitLabel: string, icon: "qr" | "refresh") => (
    <form class="space-y-4" onSubmit={submitPasswordForPairing}>
      <PasswordField
        id="pair-confirm-password"
        label={props.t("admin.current_password")}
        showLabel={props.t("app.show_password")}
        hideLabel={props.t("app.hide_password")}
        value={confirmPassword()}
        onInput={setConfirmPassword}
        autocomplete="current-password"
        disabled={pairSubmitting()}
        required
      />
      <Show when={pairError()}>
        <Alert variant="destructive"><AlertDescription>{pairError()}</AlertDescription></Alert>
      </Show>
      <DialogFooter class="border-t border-border/60 pt-4">
        <Button type="button" variant="outline" disabled={pairSubmitting()} onClick={closePairDialog}>{props.t("common.cancel")}</Button>
        <Button type="submit" disabled={pairSubmitting() || !confirmPassword()}>
          <Show when={pairSubmitting()} fallback={icon === "qr" ? <QrCode aria-hidden="true" class="size-4" /> : <Clock aria-hidden="true" class="size-4" />}>
            <Spinner role="presentation" aria-hidden="true" />
          </Show>
          {submitLabel}
        </Button>
      </DialogFooter>
    </form>
  );

  return <>
      <Dialog open={pairOpen()} onOpenChange={(open) => { if (!open) closePairDialog(); }}>
        <DialogContent
          onCloseAutoFocus={(event) => { event.preventDefault(); document.getElementById("pair-device-trigger")?.focus(); }}
          onEscapeKeyDown={(event) => { if (pairSubmitting()) event.preventDefault(); }}
          onPointerDownOutside={(event) => { if (pairSubmitting()) event.preventDefault(); }}
          class="tickify-pair-dialog flex max-h-[92dvh] w-[calc(100%-1.5rem)] max-w-lg flex-col overflow-visible p-0"
        >
          <div class="tickify-pair-body" data-phase={pairPhase()}>
            <Show when={pairPhase() === "confirm"}>
              <DialogHeader>
                <DialogTitle>{props.t("devices.pair_title")}</DialogTitle>
                <DialogDescription>{props.t("devices.pair_password_help")}</DialogDescription>
              </DialogHeader>
              <div class="mt-5">{passwordForm(props.t("devices.pair_continue"), "qr")}</div>
            </Show>

            <Show when={pairPhase() === "active" && pairing()}>
              {(active) => (
                <div class="tickify-pair-active">
                  <DialogHeader>
                    <DialogTitle id="pair-active-title" tabIndex={-1}>{props.t("devices.pair_title")}</DialogTitle>
                    <DialogDescription>{props.t("devices.pair_description")}</DialogDescription>
                  </DialogHeader>

                  <div class="tickify-pair-qr" data-blocked={pairingBlocked() ? "" : undefined}>
                    <div class="tickify-pair-qr-card" aria-hidden={pairingBlocked() ? "true" : undefined}>
                      <Show when={qrImage()} fallback={<Spinner role="presentation" aria-hidden="true" class="size-6 text-slate-500" />}>
                        <img src={qrImage()} alt={props.t("devices.qr_alt")} />
                      </Show>
                    </div>
                    <Show when={pairingBlocked()}>
                      <p class="tickify-pair-qr-blocked">
                        <TriangleAlert aria-hidden="true" class="size-4 shrink-0" />
                        {props.t("devices.qr_blocked")}
                      </p>
                    </Show>
                  </div>

                  <div class="text-center">
                    <p class="text-xs font-medium tickify-muted" id="pair-code-label">{props.t("devices.pairing_code")}</p>
                    <p class="tickify-pair-code" dir="ltr" aria-labelledby="pair-code-label" data-blocked={pairingBlocked() ? "" : undefined}>
                      <For each={pairingCodeGroups(active().code)}>{(group, index) => <span class="tickify-pair-code-group">{group}{index() < pairingCodeGroups(active().code).length - 1 ? "-" : ""}</span>}</For>
                    </p>
                    <div class="mt-2 flex flex-wrap justify-center gap-2">
                      <Button type="button" variant="outline" disabled={pairingBlocked()} onClick={() => void copyText(active().code)}>
                        <Copy aria-hidden="true" class="size-4" />
                        {props.t("devices.copy_code")}
                      </Button>
                      <Button type="button" variant="outline" disabled={pairingBlocked() || !pairingURI()} onClick={() => void copyText(pairingURI())}>
                        <Link2 aria-hidden="true" class="size-4" />
                        {props.t("devices.copy_link")}
                      </Button>
                    </div>
                  </div>

                  <p class="tickify-pair-status" role="status">
                    <Spinner role="presentation" aria-hidden="true" class="size-4" />
                    <span>{props.t("devices.waiting")}</span>
                    <span aria-hidden="true">·</span>
                    <span class="tickify-pair-countdown" data-tone={countdownTone(secondsLeft())}>
                      {props.t("devices.expires_in", { time: formatCountdown(secondsLeft()) })}
                    </span>
                  </p>

                  <div class="tickify-pair-server">
                    <span id="pair-server-label" class="tickify-pair-server-label">{props.t("devices.server_url")}</span>
                    <code id="pair-server-url" class="tickify-pair-server-value" dir="ltr" aria-labelledby="pair-server-label">{pairingServerURL() || props.publicURL}</code>
                    <Show when={loopbackServerURL() || !pairingServerURL()} fallback={<p class="tickify-pair-server-help">{props.t("devices.server_url_help")}</p>}>
                      <p class="tickify-pair-server-help" data-tone="warning">{props.t("devices.loopback_warning")}</p>
                    </Show>
                  </div>

                  <Show when={pairError()}>
                    <Alert variant="destructive"><AlertDescription>{pairError()}</AlertDescription></Alert>
                  </Show>

                  <DialogFooter class="border-t border-border/60 pt-4">
                    <Button type="button" variant="outline" onClick={closePairDialog}>{props.t("devices.cancel_pairing")}</Button>
                  </DialogFooter>
                </div>
              )}
            </Show>

            <Show when={pairPhase() === "paired"}>
              <div class="tickify-pair-result">
                <CircleCheck aria-hidden="true" class="size-10 text-success" />
                <DialogHeader class="items-center text-center">
                  <DialogTitle id="pair-paired-title" tabIndex={-1}>{props.t("devices.paired_title")}</DialogTitle>
                  <DialogDescription role="status" class="wrap-anywhere">
                    {pairedDevice()
                      ? props.t("devices.paired_named", { name: pairedDevice()!.name })
                      : props.t("devices.paired_generic")}
                  </DialogDescription>
                </DialogHeader>
                <p class="text-sm tickify-muted">{props.t("devices.paired_next")}</p>
              </div>
              <DialogFooter class="border-t border-border/60 pt-4">
                <Button type="button" onClick={closePairDialog}>{props.t("common.done")}</Button>
              </DialogFooter>
            </Show>

            <Show when={pairPhase() === "expired"}>
              <div class="tickify-pair-result">
                <Clock aria-hidden="true" class="size-10 text-warning" />
                <DialogHeader class="items-center text-center">
                  <DialogTitle id="pair-expired-title" tabIndex={-1}>{props.t("devices.expired_title")}</DialogTitle>
                  <DialogDescription role="status">{props.t("devices.expired_help")}</DialogDescription>
                </DialogHeader>
              </div>
              {passwordForm(props.t("devices.regenerate"), "refresh")}
            </Show>
          </div>
        </DialogContent>
      </Dialog>
  </>;
}
