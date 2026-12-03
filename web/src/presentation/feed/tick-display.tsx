import { For, Show } from "solid-js";
import { Badge } from "@/presentation/components/ui/badge";

import type { Tick } from "../../domain/models";

type Translate = (key: string, values?: Record<string, string | number>) => string;
export function TopicBadges(props: { topics?: string[] }) {
  return <For each={props.topics}>{(topic) => (
    <Badge variant="secondary" class="max-w-full wrap-anywhere whitespace-normal">#{topic}</Badge>
  )}</For>;
}

// Rows and decision cards name the priority in small coloured text instead of a badge. Normal shows nothing.
export function PriorityText(props: { priority: Tick["priority"]; t: Translate }) {
  return <Show when={props.priority !== "normal"}>
    <span class="tickify-priority" data-priority={props.priority}>{props.t(`status.${props.priority}`)}</span>
  </Show>;
}

export function safeWebLink(value?: string): string | undefined {
  if (!value) return undefined;
  try {
    const link = new URL(value);
    return link.protocol === "http:" || link.protocol === "https:" ? link.href : undefined;
  } catch {
    return undefined;
  }
}
