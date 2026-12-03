import { batch, createEffect, createSignal, on, onCleanup, onMount } from "solid-js";
import type { AdminAccount, Appearance, SystemInfo } from "../../domain/admin";
import { authAfterLoadFailure } from "../../domain/failure.ts";
import type { DashboardServices } from "../../domain/services";
import type { Ticker, Topic } from "../../domain/models";
import { localizedError, normalizeLanguage } from "../i18n.ts";

type FeedDriver = {
  start(): () => void;
  refreshIfIdle(): void;
};

export function createSessionController(
  services: Pick<DashboardServices, "account" | "appearance" | "catalog">,
  feed: FeedDriver,
  showError: (message: string) => void,
) {
  const [authenticated, setAuthenticated] = createSignal<boolean | null>(null);
  const [account, setAccount] = createSignal<AdminAccount>();
  const [appearance, setAppearance] = createSignal<Appearance>();
  const [system, setSystem] = createSignal<SystemInfo>();
  const [language, setLanguage] = createSignal<AdminAccount["language"]>("en");
  const [tickers, setTickers] = createSignal<Ticker[]>([]);
  const [topics, setTopics] = createSignal<Topic[]>([]);
  const [topicsStatus, setTopicsStatus] = createSignal<"loading" | "ready" | "error">("loading");
  let generation = 0;
  let topicLoad = 0;
  let pendingBootstrap: Promise<void> | undefined;

  function currentSession(epoch: number) {
    return epoch === generation && authenticated() === true;
  }

  function invalidate() {
    generation++;
    topicLoad++;
    pendingBootstrap = undefined;
    batch(() => {
      setAccount(undefined);
      setTickers([]);
      setTopics([]);
      setTopicsStatus("loading");
      setSystem(undefined);
      setAuthenticated(false);
    });
  }

  function updateAccount(next: AdminAccount) {
    const normalized = { ...next, language: normalizeLanguage(next.language) };
    setAccount(normalized);
    setLanguage(normalized.language);
  }

  async function refreshTopics() {
    const epoch = generation;
    const current = ++topicLoad;
    setTopicsStatus("loading");
    try {
      const list = await services.catalog.topics();
      if (current !== topicLoad || !currentSession(epoch)) return;
      batch(() => {
        setTopics(list);
        setTopicsStatus("ready");
      });
    } catch {
      if (current === topicLoad && currentSession(epoch)) setTopicsStatus("error");
    }
  }

  async function refreshTickers() {
    const epoch = generation;
    try {
      const list = await services.catalog.tickers();
      if (currentSession(epoch)) setTickers(list);
    } catch (cause) {
      if (currentSession(epoch)) showError(localizedError(language(), cause));
    }
  }

  function loadData() {
    if (pendingBootstrap) return pendingBootstrap;
    const epoch = generation;
    const work = bootstrap(epoch).finally(() => {
      if (pendingBootstrap === work) pendingBootstrap = undefined;
    });
    pendingBootstrap = work;
    return work;
  }

  function reloadSession() {
    if (authenticated() !== true) {
      generation++;
      pendingBootstrap = undefined;
    }
    return loadData();
  }

  async function bootstrap(epoch: number) {
    const appearanceLoad = Promise.allSettled([services.appearance.appearance().then((result) => {
      if (epoch === generation) setAppearance(result);
    })]);
    try {
      const user = await services.account.account();
      if (epoch !== generation) return;
      batch(() => {
        updateAccount(user);
        setAuthenticated(true);
        showError("");
      });
    } catch (cause) {
      if (epoch !== generation) return;
      const previous = authenticated();
      if (!authAfterLoadFailure(previous, cause)) {
        if (previous === true) invalidate();
        else setAuthenticated(false);
      }
      showError(previous === true ? localizedError(language(), cause) : "");
      return;
    }

    const [look, other] = await Promise.all([
      appearanceLoad,
      Promise.allSettled([
        services.account.system().then((result) => { if (currentSession(epoch)) setSystem(result); }),
        refreshTickers(),
        refreshTopics(),
      ]),
    ]);
    const failure = [...look, ...other].find((result) => result.status === "rejected");
    if (failure && currentSession(epoch)) showError(localizedError(language(), failure.reason));
  }

  onMount(() => {
    void loadData();
    const timer = window.setInterval(() => {
      if (authenticated()) feed.refreshIfIdle();
      else void loadData();
    }, 60_000);
    onCleanup(() => window.clearInterval(timer));
  });

  createEffect(on(authenticated, (signedIn) => {
    if (signedIn) onCleanup(feed.start());
  }));

  onCleanup(() => {
    generation++;
    topicLoad++;
  });

  return {
    authenticated, account, appearance, system, language, tickers, topics, topicsStatus,
    setTickers, setAppearance, updateAccount, refreshTopics, refreshTickers, invalidate, reloadSession,
    sessionGeneration: () => generation, currentSession,
  };
}
