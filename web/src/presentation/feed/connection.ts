import type { FeedRepository } from "../../domain/feed/repository";
import type { Tick } from "../../domain/models";

type FeedConnection = {
  loadInitial: () => Promise<void>;
  setConnected: (connected: boolean) => void;
  reconcile: (firstConnection: boolean, historyRevision?: number) => void;
  receive: (tick: Tick) => void;
};

export function startFeedConnection(subscribe: FeedRepository["subscribe"], callbacks: FeedConnection): () => void {
  let hasOpened = false;
  let initialPending = true;
  let queued: "first-open" | "refresh" | undefined;

  function reconcile(reason: "first-open" | "refresh") {
    if (initialPending) {
      if (queued !== "refresh") queued = reason;
      return;
    }
    callbacks.reconcile(reason === "first-open");
  }

  const stop = subscribe((event) => {
    switch (event.type) {
      case "open": {
        callbacks.setConnected(true);
        const reason = hasOpened ? "refresh" : "first-open";
        hasOpened = true;
        reconcile(reason);
        break;
      }
      case "error":
        queued = undefined;
        callbacks.setConnected(false);
        break;
      case "refresh":
        if (event.historyRevision === undefined) reconcile("refresh");
        else callbacks.reconcile(false, event.historyRevision);
        break;
      case "tick":
        callbacks.receive(event.tick);
        break;
    }
  });

  // Load even if the stream has not connected yet, then reconcile any missed ticks.
  void callbacks.loadInitial().then(() => {
    initialPending = false;
    if (queued) reconcile(queued);
    queued = undefined;
  });

  return () => {
    queued = undefined;
    stop();
  };
}
