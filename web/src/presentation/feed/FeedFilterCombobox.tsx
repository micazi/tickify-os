import { createMemo, For, type JSX } from "solid-js";
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
} from "@/presentation/components/ui/combobox";
import { Field, FieldLabel } from "@/presentation/components/ui/field";

type Option = { value: string; label: string };
type Props = {
  id: string;
  label: string;
  placeholder: string;
  options: Option[];
  selection: Option[];
  limit: number;
  mount?: HTMLElement;
  empty: JSX.Element;
  removeLabel: (value: string) => string;
  onChange: (values: string[]) => void;
  onSearch?: (query: string) => void;
  onOpenChange?: (open: boolean) => void;
};

// Kobalte uses option keys in a DOM selector. Keep punctuation in the
// public filter value and use a separate, encoded key for the listbox.
const optionKey = (option: Option) => `option-${encodeURIComponent(option.value)}`;

export function FeedFilterCombobox(props: Props) {
  const selected = createMemo(() => new Set(props.selection.map(({ value }) => value)));
  const available = createMemo(() => new Set(props.options.map(({ value }) => value)));
  const options = createMemo(() => [
    ...props.options,
    ...props.selection.filter(({ value }) => !available().has(value)),
  ]);

  return (
    <Field>
      <FieldLabel for={props.id}>{props.label}</FieldLabel>
      <Combobox<Option>
        multiple
        triggerMode="focus"
        allowsEmptyCollection
        options={options()}
        value={props.selection}
        optionValue={optionKey}
        optionTextValue="label"
        optionDisabled={(option) => selected().size >= props.limit && !selected().has(option.value)}
        defaultFilter={props.onSearch ? (option) => available().has(option.value) : "contains"}
        onInputChange={props.onSearch}
        onOpenChange={props.onOpenChange}
        onChange={(values) => props.onChange(values.map(({ value }) => value))}
        itemComponent={(itemProps) => (
          <ComboboxItem
            item={itemProps.item}
            class="[&>.z-combobox-item-label]:min-w-0 [&>.z-combobox-item-label]:shrink"
            onMouseDown={(event) => event.preventDefault()}
          >
            <span class="block wrap-anywhere whitespace-pre-wrap">{itemProps.item.rawValue.label}</span>
          </ComboboxItem>
        )}
      >
        <ComboboxChips>
          <For each={props.selection}>{(option) => (
            <ComboboxChip class="max-w-full" value={option} removeLabel={props.removeLabel(option.label)}>
              <span class="min-w-0 overflow-hidden text-ellipsis whitespace-pre" title={option.label}>{option.label}</span>
            </ComboboxChip>
          )}</For>
          <ComboboxChipsInput
            id={props.id}
            placeholder={props.placeholder}
            onKeyDown={(event) => { if (event.key === "Enter") event.preventDefault(); }}
          />
        </ComboboxChips>
        <ComboboxContent
          mount={props.mount}
          class="max-h-[min(14rem,var(--kb-popper-content-available-height,14rem))] motion-reduce:animate-none"
          empty={<ComboboxEmpty class="block" role="status">{props.empty}</ComboboxEmpty>}
        />
      </Combobox>
    </Field>
  );
}
