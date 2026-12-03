import { createSignal, onCleanup, Show } from "solid-js";
import ExternalLink from "lucide-solid/icons/external-link";
import RefreshCw from "lucide-solid/icons/refresh-cw";
import { AGPL_LICENSE_URL, AUTHOR_URL, compareAppVersions, GITHUB_RELEASES_URL, GITHUB_REPO_URL, normalizeReleaseTag, ReleaseCheckError, TICKIFY_WEBSITE_URL, type UpdateCheckOutcome } from "@/domain/version";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { Badge } from "@/presentation/components/ui/badge";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { sectionClass, type AdminPanelProps } from "./types";

type AboutTabProps = Pick<AdminPanelProps, "services" | "system" | "t">;

type UpdateResult = {
  status: UpdateCheckOutcome;
  latestTag: string;
  releaseURL: string;
};

function isAbortError(cause: unknown): boolean {
  return cause instanceof DOMException && cause.name === "AbortError";
}

export function AboutTab(props: AboutTabProps) {
  const [checking, setChecking] = createSignal(false);
  const [result, setResult] = createSignal<UpdateResult | null>(null);
  const [checkError, setCheckError] = createSignal("");
  let activeController: AbortController | undefined;

  onCleanup(() => {
    activeController?.abort();
  });

  async function checkForUpdates() {
    if (checking()) return;
    activeController?.abort();
    const controller = new AbortController();
    activeController = controller;
    setChecking(true);
    setCheckError("");
    try {
      const release = await props.services.release.latestRelease(controller.signal);
      if (controller.signal.aborted) return;
      const latestTag = normalizeReleaseTag(release.tag_name);
      setResult({
        status: compareAppVersions(props.system.version, release.tag_name),
        latestTag,
        releaseURL: release.html_url || GITHUB_RELEASES_URL,
      });
    } catch (cause) {
      if (isAbortError(cause) || controller.signal.aborted) return;
      setResult(null);
      if (cause instanceof ReleaseCheckError && cause.kind === "not_found") {
        setCheckError(props.t("admin.about_no_releases"));
      } else if (cause instanceof ReleaseCheckError && cause.kind === "rate_limited") {
        setCheckError(props.t("admin.about_rate_limited"));
      } else {
        setCheckError(props.t("admin.about_check_failed"));
      }
    } finally {
      if (activeController === controller) activeController = undefined;
      setChecking(false);
    }
  }

  return (
    <div class="tickify-admin-stack">
      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("admin.about_title")}</h2>
        <p class="text-sm tickify-muted">{props.t("admin.about_help")}</p>

        <div class="mt-5 space-y-5">
          <dl class="tickify-about-facts">
            <dt>{props.t("admin.about_version")}</dt>
            <dd>
              <Badge variant="secondary" class="font-mono">{props.system.version}</Badge>
            </dd>
            <dt>{props.t("admin.about_website")}</dt>
            <dd>
              <a href={TICKIFY_WEBSITE_URL} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1.5 underline underline-offset-3 hover:text-primary">
                tickify.dev
                <ExternalLink aria-hidden="true" class="size-3.5" />
              </a>
            </dd>
            <dt>{props.t("admin.about_repository")}</dt>
            <dd>
              <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1.5 underline underline-offset-3 hover:text-primary">
                {props.t("admin.about_open_github")}
                <ExternalLink aria-hidden="true" class="size-3.5" />
              </a>
            </dd>
          </dl>

          <div class="flex flex-wrap items-center gap-3">
            <Button type="button" variant="outline" disabled={checking()} onClick={() => void checkForUpdates()}>
              <RefreshCw aria-hidden="true" class={checking() ? "size-4 animate-spin" : "size-4"} />
              {checking() ? props.t("admin.about_checking_updates") : props.t("admin.about_check_updates")}
            </Button>
          </div>

          <Show when={checkError()}>
            <Alert variant="destructive">
              <AlertDescription>{checkError()}</AlertDescription>
            </Alert>
          </Show>

          <Show when={result()}>{(entry) => (
            <Alert>
              <AlertDescription class="flex flex-wrap items-center justify-between gap-3">
                <span>
                  {entry().status === "update_available"
                    ? props.t("admin.about_update_available", { version: entry().latestTag })
                    : entry().status === "up_to_date"
                      ? props.t("admin.about_up_to_date", { version: entry().latestTag })
                      : props.t("admin.about_dev_build", { version: entry().latestTag })}
                </span>
                <a href={entry().releaseURL} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-3">
                  {props.t("admin.about_view_release")}
                  <ExternalLink aria-hidden="true" class="size-3.5" />
                </a>
              </AlertDescription>
            </Alert>
          )}</Show>
        </div>
      </Card>

      <Card class={sectionClass}>
        <h2 class="font-display text-xl font-bold">{props.t("admin.license_title")}</h2>
        <div class="mt-4 space-y-3 text-sm leading-relaxed">
          <p>
            Copyright © 2026{" "}
            <a href={AUTHOR_URL} target="_blank" rel="noopener noreferrer" class="underline underline-offset-3 hover:text-primary">
              Michael Aziz (Micazi)
            </a>
            .
          </p>
          <p class="tickify-muted">{props.t("admin.license_convey")}</p>
          <p class="tickify-muted">{props.t("admin.license_warranty")}</p>
          <div class="flex flex-wrap items-center gap-4 pt-1">
            <a href={AGPL_LICENSE_URL} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1.5 underline underline-offset-3 hover:text-primary">
              {props.t("admin.license_read")}
              <ExternalLink aria-hidden="true" class="size-3.5" />
            </a>
            <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1.5 underline underline-offset-3 hover:text-primary">
              {props.t("admin.license_source")}
              <ExternalLink aria-hidden="true" class="size-3.5" />
            </a>
          </div>
        </div>
      </Card>
    </div>
  );
}
