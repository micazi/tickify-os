import { toast } from "solid-sonner";
import { writeClipboard } from "./clipboard";
import { createNotifications } from "./notification-actions";

export const notify = createNotifications(toast, writeClipboard);
