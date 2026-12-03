export function passwordPresentation(visible: boolean, showLabel: string, hideLabel: string): {
  type: "text" | "password";
  action: string;
} {
  return visible
    ? { type: "text", action: hideLabel }
    : { type: "password", action: showLabel };
}
