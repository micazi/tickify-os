import type { FeedEvent, FeedRepository } from "../../domain/feed/repository";
import type { Tick } from "../../domain/models";

type Stream = Pick<EventSource, "onopen" | "onerror" | "onmessage" | "addEventListener" | "close">;

function refreshEvent(data: string | undefined): FeedEvent {
  let revision: unknown;
  try {
    revision = JSON.parse(data ?? "{}")?.history_revision;
  } catch {
    // An unreadable refresh still requires a full catch-up.
  }
  return typeof revision === "number" && Number.isSafeInteger(revision) && revision > 0
    ? { type: "refresh", historyRevision: revision }
    : { type: "refresh" };
}

export function createFeedSubscription(
  open: () => Stream = () => new EventSource("/api/v1/stream"),
): FeedRepository["subscribe"] {
  return (receive) => {
    const stream = open();
    let closed = false;
    function emit(event: FeedEvent) {
      if (!closed) receive(event);
    }

    stream.onopen = () => emit({ type: "open" });
    stream.onerror = () => emit({ type: "error" });
    stream.addEventListener("refresh", (event) => emit(refreshEvent(event?.data)));
    stream.onmessage = (event) => {
      let tick: Tick;
      try { tick = JSON.parse(event.data); } catch { return; }
      if (tick && typeof tick === "object") emit({ type: "tick", tick });
    };

    return () => {
      closed = true;
      stream.close();
    };
  };
}
