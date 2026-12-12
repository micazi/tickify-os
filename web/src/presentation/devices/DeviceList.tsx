import { For, Show } from "solid-js";
import { relativeTime } from "../feed/format";
import { Button } from "@/presentation/components/ui/button";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/presentation/components/ui/dialog";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/presentation/components/ui/alert-dialog";
import Pencil from "lucide-solid/icons/pencil";
import Lock from "lucide-solid/icons/lock";
import Send from "lucide-solid/icons/send";
import { Badge } from "@/presentation/components/ui/badge";
import Smartphone from "lucide-solid/icons/smartphone";
import Trash2 from "lucide-solid/icons/trash";
import type { ConnectedDevice } from "../../domain/devices";
import { type createDeviceController, type DeviceProps } from "./device-controller";

export function DeviceList(props: Pick<DeviceProps, "t" | "language" | "timeZone"> & { controller: ReturnType<typeof createDeviceController> }) {
  const {
    devices, loading, loadError, devicesBusy, now,
    renameTarget, setRenameTarget, renameValue, setRenameValue, renameError,
    setRenameError, formatDate, refreshDevices, submitRename, revokeDevice,
    revokeAllDevices, sendTestPush,
  } = props.controller;
  const platformLabel = (platform: ConnectedDevice["platform"]) => props.t(`devices.platform_${platform}`);
  const absoluteDate = (value: string) => new Date(value).toLocaleString(props.language, { timeZone: props.timeZone });
  const platformSummary = (device: ConnectedDevice) => {
    const platform = device.platform !== "unknown" ? platformLabel(device.platform) : "";
    const version = device.platform_version?.trim() ?? "";
    return [platform, version].filter(Boolean).join(" ");
  };

  return <>
      <div class="mt-5" aria-busy={loading()}>
        <Show when={loadError()}>
          <Alert variant="destructive" class="mb-4">
            <AlertDescription class="flex flex-wrap items-center justify-between gap-2">
              <span>{loadError()}</span>
              <Button type="button" variant="outline" size="sm" onClick={() => void refreshDevices()}>{props.t("feed.retry")}</Button>
            </AlertDescription>
          </Alert>
        </Show>

        <Show when={!loading()} fallback={<p role="status" class="text-sm tickify-muted">{props.t("devices.loading")}</p>}>
          <Show when={!loadError()}>
            <Show when={devices().length} fallback={
              <div class="tickify-devices-empty">
                <Smartphone aria-hidden="true" class="size-6 tickify-muted" />
                <p class="font-semibold">{props.t("devices.empty")}</p>
                <p class="text-sm tickify-muted">{props.t("devices.empty_help")}</p>
              </div>
            }>
              <ul aria-label={props.t("devices.title")}>
                <For each={devices()}>
                  {(device) => (
                    <li class="tickify-device-row">
                      <Smartphone aria-hidden="true" class="mt-1 size-4 shrink-0 tickify-muted" />
                      <div class="min-w-0 flex-1">
                        <p class="flex flex-wrap items-center gap-2 font-medium wrap-anywhere">
                          {device.name}
                          <Show when={device.encrypted}>
                            <Badge variant="secondary" class="gap-1" title={props.t("devices.encrypted_help")}>
                              <Lock aria-hidden="true" class="size-3" />
                              {props.t("devices.encrypted")}
                            </Badge>
                          </Show>
                        </p>
                        <p class="mt-1 text-xs tickify-muted">
                          <Show when={platformSummary(device)}>{(label) => <span>{label()} · </span>}</Show>
                          <time dateTime={device.last_seen_at} title={absoluteDate(device.last_seen_at)}>
                            {props.t("devices.active_ago", { time: relativeTime(device.last_seen_at, now(), props.language) })}
                          </time>
                        </p>
                        <Show when={device.app_version}>
                          <p class="mt-0.5 text-xs tickify-muted">
                            {props.t("devices.app_version", { version: device.app_version })}
                          </p>
                        </Show>
                        <Show when={device.push}>
                          {(state) => <p class="mt-0.5 text-xs tickify-muted">{props.t(`devices.push_${state()}`)}</p>}
                        </Show>
                      </div>
                      <div class="tickify-device-actions">
                        <Show when={device.push === "ready"}>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            disabled={devicesBusy()}
                            aria-label={props.t("devices.test_push_named", { name: device.name })}
                            onClick={() => void sendTestPush(device.id)}
                          >
                            <Send aria-hidden="true" class="size-4" />
                            {props.t("devices.test_push")}
                          </Button>
                        </Show>
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          disabled={devicesBusy()}
                          aria-label={props.t("devices.rename_named", { name: device.name })}
                          onClick={() => {
                            setRenameError("");
                            setRenameValue(device.name);
                            setRenameTarget(device);
                          }}
                        >
                          <Pencil aria-hidden="true" class="size-4" />
                          {props.t("devices.rename")}
                        </Button>
                        <AlertDialog>
                          <AlertDialogTrigger as={Button} type="button" variant="ghost" size="sm" class="text-destructive" disabled={devicesBusy()} aria-label={props.t("devices.revoke_named", { name: device.name })}>
                            <Trash2 aria-hidden="true" class="size-4" />
                            {props.t("devices.revoke")}
                          </AlertDialogTrigger>
                          <AlertDialogContent>
                            <AlertDialogHeader>
                              <AlertDialogTitle class="wrap-anywhere">{props.t("devices.revoke_named", { name: device.name })}</AlertDialogTitle>
                              <AlertDialogDescription>{props.t("devices.revoke_confirm")}</AlertDialogDescription>
                            </AlertDialogHeader>
                            <AlertDialogFooter>
                              <AlertDialogCancel>{props.t("common.cancel")}</AlertDialogCancel>
                              <AlertDialogAction variant="destructive" class="tickify-danger" onClick={() => void revokeDevice(device.id)}>{props.t("devices.revoke")}</AlertDialogAction>
                            </AlertDialogFooter>
                          </AlertDialogContent>
                        </AlertDialog>
                      </div>
                    </li>
                  )}
                </For>
              </ul>
              <div class="tickify-devices-footer">
                <AlertDialog>
                  <AlertDialogTrigger as={Button} type="button" variant="ghost" size="sm" class="text-destructive" disabled={devicesBusy()}>
                    {props.t("devices.revoke_all")}
                  </AlertDialogTrigger>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle>{props.t("devices.revoke_all_title", { count: devices().length })}</AlertDialogTitle>
                      <AlertDialogDescription>{props.t("devices.revoke_all_confirm")}</AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>{props.t("common.cancel")}</AlertDialogCancel>
                      <AlertDialogAction variant="destructive" class="tickify-danger" onClick={() => void revokeAllDevices()}>{props.t("devices.revoke_all")}</AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </div>
            </Show>
          </Show>
        </Show>
      </div>
      <Dialog open={!!renameTarget()} onOpenChange={(open) => { if (!open && !devicesBusy()) setRenameTarget(undefined); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{props.t("devices.rename_title")}</DialogTitle>
            <DialogDescription>{props.t("devices.rename_help")}</DialogDescription>
          </DialogHeader>
          <form class="mt-4 space-y-4" onSubmit={submitRename}>
            <Field>
              <FieldLabel for="rename-device-name">{props.t("devices.name_label")}</FieldLabel>
              <Input
                id="rename-device-name"
                value={renameValue()}
                onInput={(event) => setRenameValue(event.currentTarget.value)}
                disabled={devicesBusy()}
                maxLength={100}
                required
              />
            </Field>
            <Show when={renameTarget()}>
              {(target) => (
                <dl class="tickify-device-facts">
                  <dt>{props.t("devices.paired_at")}</dt><dd><time dateTime={target().created_at}>{formatDate(target().created_at)}</time></dd>
                  <dt>{props.t("devices.last_active")}</dt><dd><time dateTime={target().last_seen_at}>{formatDate(target().last_seen_at)}</time></dd>
                  <dt>{props.t("devices.token_label")}</dt><dd class="font-mono" dir="ltr">{target().token_prefix}…</dd>
                </dl>
              )}
            </Show>
            <Show when={renameError()}>
              <Alert variant="destructive"><AlertDescription>{renameError()}</AlertDescription></Alert>
            </Show>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={devicesBusy()} onClick={() => setRenameTarget(undefined)}>{props.t("common.cancel")}</Button>
              <Button type="submit" disabled={devicesBusy() || !renameValue().trim()}>{props.t("common.save")}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
  </>;
}
