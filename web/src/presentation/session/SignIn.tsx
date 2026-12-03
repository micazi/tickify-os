import { createSignal, Show } from "solid-js";
import { PasswordField } from "../components/PasswordField";
import { localizedError } from "../i18n";
import { Button } from "@/presentation/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from "@/presentation/components/ui/card";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel, FieldDescription } from "@/presentation/components/ui/field";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { AGPL_LICENSE_URL, GITHUB_REPO_URL } from "@/domain/version";

import type { AccountRepository } from "../../domain/admin";
import type { DashboardFeedback } from "../shell/feedback";

export function createSignIn(repository: AccountRepository, reloadSession: () => Promise<void>, feedback: DashboardFeedback) {
  const { setBusy, setError, showError, language } = feedback;
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [authCode, setAuthCode] = createSignal("");
  const [needs2FA, setNeeds2FA] = createSignal(false);
  async function signIn(event: SubmitEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const result = await repository.signIn(username(), password(), authCode());
      if (result.requires_2fa) { setNeeds2FA(true); return; }
      setPassword("");
      setAuthCode("");
      setNeeds2FA(false);
      await reloadSession();
    } catch (cause) {
      showError(localizedError(language(), cause));
    } finally {
      setBusy(false);
    }
  }

  return { username, setUsername, password, setPassword, authCode, setAuthCode, needs2FA, signIn };
}

export function SignIn(props: { controls: ReturnType<typeof createSignIn>; feedback: DashboardFeedback }) {
  const { username, setUsername, password, setPassword, authCode, setAuthCode, needs2FA, signIn } = props.controls;
  const { t, busy, error } = props.feedback;
  return (
    <>
            <Card class="tickify-login-card gap-0 py-0">
              <CardHeader class="pt-7"><CardTitle><h1 class="font-display text-2xl font-bold">{t("app.welcome")}</h1></CardTitle><CardDescription>{t("app.sign_in_help")}</CardDescription></CardHeader>
              <CardContent class="pb-7">
              <form class="mt-6 space-y-4" onSubmit={signIn}>
                <Field><FieldLabel for="login-username">{t("app.username")}</FieldLabel><Input id="login-username" value={username()} onInput={(e) => setUsername(e.currentTarget.value)} autocomplete="username" required /></Field>
                <PasswordField id="login-password" label={t("app.password")} showLabel={t("app.show_password")} hideLabel={t("app.hide_password")} value={password()} onInput={setPassword} autocomplete="current-password" required />
                <Show when={needs2FA()}><Field><FieldLabel for="login-code">{t("app.auth_code")}</FieldLabel><Input id="login-code" value={authCode()} onInput={(e) => setAuthCode(e.currentTarget.value)} autocomplete="one-time-code" required /><FieldDescription>{t("app.auth_code_help")}</FieldDescription></Field></Show>
                <Show when={error()}><Alert variant="destructive"><AlertDescription>{error()}</AlertDescription></Alert></Show>
                <Button type="submit" disabled={busy()} class="w-full">{t("app.sign_in")}</Button>
              </form>
              </CardContent>
            </Card>
            <p class="tickify-login-legal tickify-muted">
              Tickify OS ·{" "}
              <a href={AGPL_LICENSE_URL} target="_blank" rel="noopener noreferrer">{t("app.license_short")}</a>
              {" · "}
              <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer">{t("app.source")}</a>
            </p>
    </>
  );
}
