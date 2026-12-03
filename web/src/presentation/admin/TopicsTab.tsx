import { createSignal, For, Show } from "solid-js";
import { notify } from "../notifications";
import { localizedError, type Language } from "../i18n";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { Textarea } from "@/presentation/components/ui/textarea";
import { AlertDialog, AlertDialogTrigger, AlertDialogContent, AlertDialogHeader, AlertDialogTitle, AlertDialogDescription, AlertDialogFooter, AlertDialogCancel, AlertDialogAction } from "@/presentation/components/ui/alert-dialog";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { Dialog, DialogTrigger, DialogContent, DialogHeader, DialogTitle, DialogFooter } from "@/presentation/components/ui/dialog";
import Plus from "lucide-solid/icons/plus";
import Trash2 from "lucide-solid/icons/trash";
import type { Accessor } from "solid-js";
import { sectionClass, type AdminPanelProps } from "./types";

type TopicsProps = Pick<AdminPanelProps, "account" | "services" | "onRefreshTopics" | "onRefreshTickers" | "t">;

export function createTopicsControls(props: TopicsProps, language: Accessor<Language>) {
  const [topicName, setTopicName] = createSignal("");
  const [topicDescription, setTopicDescription] = createSignal("");
  const [topicBusy, setTopicBusy] = createSignal(false);
  const [topicError, setTopicError] = createSignal("");
  const [topicDialogOpen, setTopicDialogOpen] = createSignal(false);
  function changeTopicDialog(open: boolean) {
    if (!open && topicBusy()) return;
    setTopicDialogOpen(open);
    setTopicError("");
    if (!open) { setTopicName(""); setTopicDescription(""); }
  }
  const topicDate = (value: string) => new Date(value).toLocaleDateString(language(), { timeZone: props.account.time_zone });

  async function createTopic(event: SubmitEvent) {
    event.preventDefault();
    if (topicBusy()) return;
    setTopicBusy(true);
    setTopicError("");
    try {
      await props.services.catalog.createTopic(topicName().trim(), topicDescription().trim());
      setTopicName("");
      setTopicDescription("");
      setTopicDialogOpen(false);
      notify.success(props.t("topics.created"));
      await props.onRefreshTopics();
    } catch (cause) {
      setTopicError(localizedError(language(), cause));
    } finally {
      setTopicBusy(false);
    }
  }

  async function deleteTopic(name: string) {
    if (topicBusy()) return;
    setTopicBusy(true);
    setTopicError("");
    try {
      await props.services.catalog.deleteTopic(name);
      notify.success(props.t("topics.deleted"));
      await Promise.all([props.onRefreshTopics(), props.onRefreshTickers()]);
    } catch (cause) {
      setTopicError(localizedError(language(), cause));
      return;
    } finally {
      setTopicBusy(false);
    }
    document.getElementById("add-topic-trigger")?.focus();
  }
  return {
    topicName, setTopicName, topicDescription, setTopicDescription, topicBusy,
    topicError, topicDialogOpen, changeTopicDialog, topicDate, createTopic,
    deleteTopic,
  };
}

export function TopicsTab(props: Pick<AdminPanelProps, "topics" | "topicsStatus" | "onRefreshTopics" | "t"> & { controls: ReturnType<typeof createTopicsControls> }) {
  const {
    topicName, setTopicName, topicDescription, setTopicDescription, topicBusy,
    topicError, topicDialogOpen, changeTopicDialog, topicDate, createTopic,
    deleteTopic,
  } = props.controls;
  return (
      <Card class={sectionClass}>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h2 class="font-display text-xl font-bold">{props.t("admin.topics_tab")}</h2>
          <Dialog open={topicDialogOpen()} onOpenChange={changeTopicDialog}>
            <DialogTrigger as={Button} id="add-topic-trigger" type="button" disabled={topicBusy()}><Plus aria-hidden="true" class="size-4" />{props.t("topics.add")}</DialogTrigger>
            <DialogContent showCloseButton={!topicBusy()}>
              <DialogHeader>
                <DialogTitle>{props.t("topics.add")}</DialogTitle>
              </DialogHeader>
              <form class="mt-4 space-y-4" onSubmit={createTopic}>
                <Field>
                  <FieldLabel for="topic-name">{props.t("topics.name")}</FieldLabel>
                  <Input id="topic-name" required value={topicName()} disabled={topicBusy()} onInput={(event) => setTopicName(event.currentTarget.value)} />
                </Field>
                <Field>
                  <FieldLabel for="topic-description">{props.t("topics.description")}</FieldLabel>
                  <Textarea id="topic-description" value={topicDescription()} disabled={topicBusy()} onInput={(event) => setTopicDescription(event.currentTarget.value)} />
                </Field>
                <Show when={topicError()}><Alert variant="destructive"><AlertDescription>{topicError()}</AlertDescription></Alert></Show>
                <DialogFooter>
                  <Button type="button" variant="outline" disabled={topicBusy()} onClick={() => changeTopicDialog(false)}>{props.t("common.cancel")}</Button>
                  <Button type="submit" disabled={topicBusy() || !topicName().trim()}>{props.t("topics.create")}</Button>
                </DialogFooter>
              </form>
            </DialogContent>
          </Dialog>
        </div>
        <Show when={topicError() && !topicDialogOpen()}><Alert variant="destructive" class="mt-3"><AlertDescription>{topicError()}</AlertDescription></Alert></Show>
        <Show when={props.topicsStatus === "loading"}><p class="mt-3 text-sm tickify-muted" role="status">{props.t("topics.loading")}</p></Show>
        <Show when={props.topicsStatus === "error"}>
          <Alert variant="destructive" class="mt-3">
            <AlertDescription>{props.t("topics.load_error")}</AlertDescription>
            <Button type="button" variant="outline" size="sm" onClick={() => void props.onRefreshTopics()}>{props.t("feed.retry")}</Button>
          </Alert>
        </Show>
        <Show when={props.topicsStatus === "ready" && !props.topics.length}>
          <p class="mt-3 text-sm tickify-muted">{props.t("topics.empty")}</p>
        </Show>
        <Show when={props.topics.length}>
          <ul class="mt-2">
            <For each={props.topics}>{(topic) => (
              <li class="flex flex-wrap items-start justify-between gap-2 border-b border-border py-3 last:border-0">
                <div class="min-w-0 flex-1 wrap-anywhere">
                  <h3 class="font-semibold">{topic.name}</h3>
                  <Show when={topic.description}><p class="mt-1 whitespace-pre-wrap text-sm tickify-muted">{topic.description}</p></Show>
                  <time class="mt-1 block text-xs tickify-muted" dateTime={topic.created_at}>{topicDate(topic.created_at)}</time>
                </div>
                <AlertDialog>
                  <AlertDialogTrigger as={Button} type="button" variant="ghost" size="sm" class="text-destructive" disabled={topicBusy()} aria-label={props.t("topics.delete_named", { name: topic.name })}>
                    <Trash2 aria-hidden="true" class="size-4" />{props.t("topics.delete")}
                  </AlertDialogTrigger>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle class="wrap-anywhere">{props.t("topics.delete_named", { name: topic.name })}</AlertDialogTitle>
                      <AlertDialogDescription>{props.t("topics.delete_warning")}</AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>{props.t("common.cancel")}</AlertDialogCancel>
                      <AlertDialogAction variant="destructive" class="tickify-danger" onClick={() => void deleteTopic(topic.name)}>{props.t("topics.delete")}</AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </li>
            )}</For>
          </ul>
        </Show>
      </Card>
  );
}
