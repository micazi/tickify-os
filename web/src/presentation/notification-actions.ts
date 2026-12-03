type NotificationOptions = { id?: string; duration?: number };
type NotificationSink = Record<"success" | "warning" | "error", (message: string, options?: NotificationOptions) => unknown>;

export function createNotifications(sink: NotificationSink, writeClipboard: (text: string) => Promise<void>) {
  return {
    success: (message: string, options?: NotificationOptions) => sink.success(message, { duration: 4000, ...options }),
    warning: (message: string, options?: NotificationOptions) => sink.warning(message, { duration: 6000, ...options }),
    error: (message: string, options?: NotificationOptions) => sink.error(message, { duration: 7000, ...options }),
    async copy(text: string, messages: { success: string; error: string }): Promise<boolean> {
      try {
        await writeClipboard(text);
        sink.success(messages.success, { id: "clipboard", duration: 4000 });
        return true;
      } catch {
        sink.error(messages.error, { id: "clipboard", duration: 7000 });
        return false;
      }
    },
  };
}
