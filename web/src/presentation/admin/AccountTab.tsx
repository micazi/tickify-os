import { createEffect, createSignal, For, onMount, Show } from "solid-js";
import { notify } from "../notifications";
import { qrDataURL, sessionDevice } from "./display";
import type { AdminSession } from "@/domain/admin";
import { localizedError } from "../i18n";
import { PasswordField } from "../components/PasswordField";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { Dialog, DialogTrigger, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@/presentation/components/ui/dialog";
import { Badge } from "@/presentation/components/ui/badge";
import Copy from "lucide-solid/icons/copy";
import LogOut from "lucide-solid/icons/log-out";
import Monitor from "lucide-solid/icons/monitor";
import RefreshCw from "lucide-solid/icons/refresh-cw";
import ShieldCheck from "lucide-solid/icons/shield-check";
import type { Accessor } from "solid-js";
import { sectionClass, type AdminPanelProps } from "./types";

type AccountProps = Pick<AdminPanelProps, "account" | "services" | "onAccount" | "onSignOut" | "t">;

export function createAccountControls(props: AccountProps, busy: Accessor<boolean>, setBusy: (busy: boolean) => void, perform: (action: () => Promise<void>) => Promise<void>) {
  const [currentPassword, setCurrentPassword] = createSignal("");
  const [newPassword, setNewPassword] = createSignal("");
  const [setupPassword, setSetupPassword] = createSignal("");
  const [setupDialogOpen, setSetupDialogOpen] = createSignal(false);
  const [setupError, setSetupError] = createSignal("");
  const [sessions, setSessions] = createSignal<AdminSession[]>([]);
  const [sessionsLoading, setSessionsLoading] = createSignal(true);
  const [sessionsError, setSessionsError] = createSignal("");
  const [setupSecret, setSetupSecret] = createSignal("");
  const [qrImage, setQRImage] = createSignal("");
  const [verifyCode, setVerifyCode] = createSignal("");
  createEffect(() => {
    if (setupSecret()) queueMicrotask(() => {
      if (setupSecret()) document.getElementById("factor-verify-code")?.focus();
    });
  });
  const [factorPassword, setFactorPassword] = createSignal("");
  const [factorCode, setFactorCode] = createSignal("");
  const [recoveryCodes, setRecoveryCodes] = createSignal<string[]>([]);
  async function refreshAccount() {
    props.onAccount(await props.services.account.account());
    await refreshSessions();
  }

  async function refreshSessions() {
    setSessionsLoading(true);
    setSessionsError("");
    try { setSessions(await props.services.account.sessions()); }
    catch (cause) { const message = localizedError(props.account.language, cause); setSessionsError(message); notify.error(message, { id: "sessions-error" }); }
    finally { setSessionsLoading(false); }
  }

  onMount(() => { void refreshSessions(); });
  const sessionDate = (value: string) => new Date(value).toLocaleString(props.account.language, { timeZone: props.account.time_zone });

  function changeSetupDialog(open: boolean) {
    if (busy()) return;
    setSetupDialogOpen(open);
    setSetupPassword("");
    setSetupError("");
  }

  function changePassword(event: SubmitEvent) {
    event.preventDefault();
    void perform(async () => {
      await props.services.account.changePassword(currentPassword(), newPassword());
      setCurrentPassword("");
      setNewPassword("");
      await refreshSessions();
      notify.success(props.t("admin.password_changed"));
    });
  }

  async function start2FA(event: SubmitEvent) {
    event.preventDefault();
    if (busy()) return;
    setBusy(true);
    setSetupError("");
    try {
      const setup = await props.services.account.startTwoFactor(setupPassword());
      setQRImage(await qrDataURL(setup.uri));
      setSetupSecret(setup.secret);
      setSetupPassword("");
      setSetupDialogOpen(false);
    } catch (cause) { const message = localizedError(props.account.language, cause); setSetupError(message); notify.error(message, { id: "2fa-setup-error" }); }
    finally { setBusy(false); }
  }

  function confirm2FA(event: SubmitEvent) {
    event.preventDefault();
    void perform(async () => {
      const result = await props.services.account.confirmTwoFactor(verifyCode());
      setRecoveryCodes(result.recovery_codes);
      notify.success(props.t("notifications.two_factor_enabled"));
      setSetupSecret("");
      setQRImage("");
      setVerifyCode("");
      await refreshAccount();
    });
  }

  function manage2FA(action: "disable" | "recovery") {
    void perform(async () => {
      if (action === "disable") {
        await props.services.account.disableTwoFactor(factorPassword(), factorCode());
        setRecoveryCodes([]);
      } else {
        const result = await props.services.account.regenerateRecoveryCodes(factorPassword(), factorCode());
        setRecoveryCodes(result.recovery_codes);
      }
      setFactorPassword("");
      setFactorCode("");
      await refreshAccount();
      notify.success(props.t("common.saved"));
    });
  }

  function signOut() {
    void perform(async () => {
      await props.services.account.signOut();
      props.onSignOut();
    });
  }
  function revokeOtherSessions() {
    void perform(async () => {
      await props.services.account.revokeOtherSessions();
      await refreshSessions();
      notify.success(props.t("common.saved"));
    });
  }
  return {
    currentPassword, setCurrentPassword, newPassword, setNewPassword, setupPassword,
    setSetupPassword, setupDialogOpen, setupError, sessions, sessionsLoading,
    sessionsError, setupSecret, setSetupSecret, qrImage, setQRImage,
    verifyCode, setVerifyCode, factorPassword, setFactorPassword, factorCode,
    setFactorCode, recoveryCodes, sessionDate, changeSetupDialog, changePassword,
    start2FA, confirm2FA, manage2FA, refreshSessions, signOut,
    revokeOtherSessions,
  };
}

export function AccountTab(props: Pick<AccountProps, "account" | "t"> & { controls: ReturnType<typeof createAccountControls>; busy: Accessor<boolean>; openTab: (tab: string) => void; copyText: (text: string) => Promise<unknown> }) {
  const {
    currentPassword, setCurrentPassword, newPassword, setNewPassword, setupPassword,
    setSetupPassword, setupDialogOpen, setupError, sessions, sessionsLoading,
    sessionsError, setupSecret, setSetupSecret, qrImage, setQRImage,
    verifyCode, setVerifyCode, factorPassword, setFactorPassword, factorCode,
    setFactorCode, recoveryCodes, sessionDate, changeSetupDialog, changePassword,
    start2FA, confirm2FA, manage2FA, refreshSessions, signOut,
    revokeOtherSessions,
  } = props.controls;
  const { busy, openTab, copyText } = props;
  return (
      <div class="tickify-admin-stack">
        <Card class={sectionClass}>
          <h2 class="font-display text-xl font-bold">{props.t("admin.password_title")}</h2>
          <p class="mt-1 text-sm tickify-muted">{props.t("admin.password_rule")}</p>
          <p class="mt-1 text-sm tickify-muted">{props.t("admin.devices_stay_signed_in")} <Button type="button" variant="link" class="h-auto p-0 align-baseline" onClick={() => openTab("devices")}>{props.t("admin.manage_devices")}</Button></p>
          <p class="mt-3 text-sm"><span class="tickify-muted">{props.t("app.username")}:</span> <strong>{props.account.username}</strong></p>
          <form class="mt-5 space-y-4" onSubmit={changePassword}>
            <PasswordField id="account-current-password" label={props.t("admin.current_password")} showLabel={props.t("app.show_password")} hideLabel={props.t("app.hide_password")} value={currentPassword()} onInput={setCurrentPassword} autocomplete="current-password" required />
            <PasswordField id="account-new-password" label={props.t("admin.new_password")} showLabel={props.t("app.show_password")} hideLabel={props.t("app.hide_password")} value={newPassword()} onInput={setNewPassword} autocomplete="new-password" minLength={12} required />
            <Button
              size="lg" type="submit" disabled={busy()}>{props.t("admin.password_title")}</Button>
          </form>
        </Card>

        <Card class={sectionClass}>
          <h2 class="font-display text-xl font-bold">{props.t("admin.two_factor_title")}</h2>
          <p class="mt-1 text-sm tickify-muted">{props.t(props.account.totp_enabled ? "admin.two_factor_on" : "admin.two_factor_off")}</p>
          <Show when={!props.account.totp_enabled}>
            <Show when={!setupSecret()} fallback={
              <div class="mt-5 space-y-4">
                <p class="text-sm">{props.t("admin.two_factor_setup_help")}</p>
                <Show when={qrImage()}><img src={qrImage()} alt={props.t("admin.qr_alt")} width="240" height="240" class="rounded-xl border border-border bg-white p-2" /></Show>
                <div><p class="text-sm font-medium">{props.t("admin.two_factor_secret")}</p><code class="mt-1 block break-all rounded-lg bg-muted p-3 text-sm" dir="ltr">{setupSecret()}</code></div>
                <form class="flex flex-wrap items-end gap-3" onSubmit={confirm2FA}>
                  <Field class="min-w-48 flex-1"><FieldLabel for="factor-verify-code">{props.t("app.auth_code")}</FieldLabel><Input id="factor-verify-code" inputMode="numeric" autocomplete="one-time-code" value={verifyCode()} onInput={(event) => setVerifyCode(event.currentTarget.value)} required /></Field>
                  <Button type="submit" disabled={busy()}>{props.t("admin.two_factor_confirm")}</Button>
                </form>
                <Button type="button" variant="ghost" size="sm" onClick={() => { setSetupSecret(""); setQRImage(""); }}>{props.t("common.cancel")}</Button>
              </div>
            }>
              <Dialog open={setupDialogOpen()} onOpenChange={changeSetupDialog}>
                <DialogTrigger as={Button} type="button" class="mt-5 w-fit self-start" disabled={busy()}><ShieldCheck aria-hidden="true" class="size-4" />{props.t("admin.two_factor_setup")}</DialogTrigger>
                <DialogContent showCloseButton={!busy()}>
                  <DialogHeader>
                    <DialogTitle>{props.t("admin.two_factor_setup")}</DialogTitle>
                    <DialogDescription>{props.t("admin.two_factor_password_help")}</DialogDescription>
                  </DialogHeader>
                  <form class="mt-5 space-y-4" onSubmit={start2FA}>
                    <PasswordField id="factor-setup-password" label={props.t("admin.current_password")} showLabel={props.t("app.show_password")} hideLabel={props.t("app.hide_password")} value={setupPassword()} onInput={setSetupPassword} autocomplete="current-password" required />
                    <Show when={setupError()}><Alert variant="destructive"><AlertDescription>{setupError()}</AlertDescription></Alert></Show>
                    <DialogFooter>
                      <Button type="button" variant="outline" disabled={busy()} onClick={() => changeSetupDialog(false)}>{props.t("common.cancel")}</Button>
                      <Button type="submit" disabled={busy() || !setupPassword()}><ShieldCheck aria-hidden="true" class="size-4" />{props.t("admin.two_factor_setup")}</Button>
                    </DialogFooter>
                  </form>
                </DialogContent>
              </Dialog>
            </Show>
          </Show>
          <Show when={props.account.totp_enabled}>
            <p class="mt-4 text-sm">{props.t("admin.recovery_remaining", { count: props.account.recovery_codes_remaining })}</p>
            <p class="mt-3 text-sm tickify-muted">{props.t("admin.recovery_confirm")}</p>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
              <PasswordField id="factor-manage-password" label={props.t("admin.current_password")} showLabel={props.t("app.show_password")} hideLabel={props.t("app.hide_password")} value={factorPassword()} onInput={setFactorPassword} autocomplete="current-password" />
              <Field><FieldLabel for="factor-manage-code">{props.t("app.auth_code")}</FieldLabel><Input id="factor-manage-code" value={factorCode()} onInput={(event) => setFactorCode(event.currentTarget.value)} /></Field>
            </div>
            <div class="mt-4 flex flex-wrap gap-2">
              <Button type="button" disabled={busy() || !factorPassword() || !factorCode()} variant="outline" size="sm" onClick={() => manage2FA("recovery")}>{props.t("admin.recovery_regenerate")}</Button>
              <Button type="button" disabled={busy() || !factorPassword() || !factorCode()} variant="destructive" size="sm" onClick={() => manage2FA("disable")}>{props.t("admin.two_factor_disable")}</Button>
            </div>
          </Show>
          <Show when={recoveryCodes().length > 0}>
            <Alert class="mt-5 border-warning/40 bg-warning/10 p-4">
              <h3 class="font-semibold">{props.t("admin.recovery_title")}</h3>
              <p class="mt-1 text-sm">{props.t("admin.recovery_help")}</p>
              <ul class="mt-3 grid gap-2 sm:grid-cols-2" dir="ltr"><For each={recoveryCodes()}>{(code) => <li><code class="font-mono text-sm">{code}</code></li>}</For></ul>
              <Button type="button" variant="outline" size="sm" class="mt-4" onClick={() => void copyText(recoveryCodes().join("\n"))}><Copy aria-hidden="true" class="size-4" />{props.t("common.copy")}</Button>
            </Alert>
          </Show>
        </Card>

        <Card class={sectionClass}>
          <h2 class="font-display text-xl font-bold">{props.t("admin.sessions_title")}</h2>
          <p class="mt-1 text-sm tickify-muted">{props.t("admin.sessions_help")}</p>
          <div class="mt-5" aria-busy={sessionsLoading()}>
            <Show when={sessionsError()}><Alert variant="destructive"><AlertDescription>{sessionsError()}</AlertDescription></Alert></Show>
            <Show when={!sessionsLoading()} fallback={<p role="status" class="text-sm tickify-muted">{props.t("admin.sessions_loading")}</p>}>
              <Show when={!sessionsError()}>
                <ul aria-label={props.t("admin.sessions_title")}>
                  <For each={sessions()} fallback={<li class="text-sm tickify-muted">{props.t("admin.sessions_empty")}</li>}>{(session) => {
                    const device = sessionDevice(session.user_agent);
                    return <li class="flex items-start gap-3 border-b border-border py-4 first:pt-0 last:border-0">
                      <Monitor aria-hidden="true" class="mt-1 size-4 shrink-0 tickify-muted" />
                      <div class="min-w-0 flex-1">
                        <div class="flex flex-wrap items-center gap-2"><span class="text-sm font-medium">{device.browser ?? props.t("admin.session_unknown_browser")} · {device.platform ?? props.t("admin.session_unknown_device")}</span><Show when={session.current}><Badge variant="secondary">{props.t("admin.session_current")}</Badge></Show></div>
                        <p class="mt-1 text-xs tickify-muted">{props.t("admin.session_created")}: <time dateTime={session.created_at}>{sessionDate(session.created_at)}</time></p>
                        <p class="mt-1 text-xs tickify-muted">{props.t("admin.session_expires")}: <time dateTime={session.expires_at}>{sessionDate(session.expires_at)}</time></p>
                      </div>
                    </li>;
                  }}</For>
                </ul>
              </Show>
            </Show>
          </div>
          <div class="mt-5 flex flex-wrap gap-2">
            <Button type="button" disabled={sessionsLoading() || busy()} variant="ghost" onClick={() => void refreshSessions()}><RefreshCw aria-hidden="true" class="size-4" />{props.t("admin.sessions_refresh")}</Button>
            <Button type="button" disabled={busy()} variant="outline" onClick={revokeOtherSessions}>{props.t("admin.sessions_revoke")}</Button>
            <Button type="button" disabled={busy()} variant="ghost" onClick={signOut}><LogOut aria-hidden="true" class="size-4" />{props.t("app.sign_out")}</Button>
          </div>
        </Card>
      </div>
  );
}
