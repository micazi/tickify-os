// Tickify custom component, written to the Zaidan registry shape (@zaidan/toggle-group,
// https://zaidan.carere.dev/r/kobalte/toggle-group.json). The registry could not be reached from the
// build environment, so this file wraps Kobalte's ToggleGroup directly and reuses the
// `.z-toggle*` and `.z-toggle-group*` styles that already ship in styles/base.css. See ./CUSTOM.md.
import type { PolymorphicProps } from "@kobalte/core/polymorphic";
import * as ToggleGroupPrimitive from "@kobalte/core/toggle-group";
import { type ComponentProps, splitProps, type ValidComponent } from "solid-js";
import { cn } from "@/presentation/lib/utils";

type ToggleGroupProps<T extends ValidComponent = "div"> = PolymorphicProps<
  T,
  ToggleGroupPrimitive.ToggleGroupRootProps<T>
> &
  Pick<ComponentProps<T>, "class" | "children">;

const ToggleGroup = <T extends ValidComponent = "div">(props: ToggleGroupProps<T>) => {
  const [local, others] = splitProps(props as ToggleGroupProps, ["class"]);
  return (
    <ToggleGroupPrimitive.Root
      data-slot="toggle-group"
      class={cn("group/toggle-group z-toggle-group flex w-fit items-center", local.class)}
      {...others}
    />
  );
};

type ToggleGroupItemProps<T extends ValidComponent = "button"> = PolymorphicProps<
  T,
  ToggleGroupPrimitive.ToggleGroupItemProps<T>
> &
  Pick<ComponentProps<T>, "class" | "children">;

const ToggleGroupItem = <T extends ValidComponent = "button">(props: ToggleGroupItemProps<T>) => {
  const [local, others] = splitProps(props as ToggleGroupItemProps, ["class"]);
  return (
    <ToggleGroupPrimitive.Item
      data-slot="toggle-group-item"
      class={cn("z-toggle z-toggle-size-sm z-toggle-group-item inline-flex shrink-0 items-center justify-center whitespace-nowrap outline-none focus-visible:ring-[3px] disabled:pointer-events-none disabled:opacity-50 data-pressed:bg-background", local.class)}
      {...others}
    />
  );
};

export { ToggleGroup, ToggleGroupItem };
