import { useState } from "react";
import { ChevronsUpDown } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
import { cn } from "@/lib/utils";

// Generic typeahead combobox. Provides the trigger button + popover + cmdk
// filtering. Options can be plain strings or {value, label} objects.
//
// Props:
//   value           — currently selected value (string)
//   onChange        — called with the new value
//   options         — array of strings or {value, label} objects
//   placeholder     — placeholder shown in the trigger when no value
//   searchPlaceholder — placeholder for the search input inside the popover
//   emptyMessage    — text shown when no options match
//   allowCustomValue — when true, lets users pick the search term verbatim
//                     (shows "Use \"foo\"" item). Defaults to false.
//   clearable       — when true and a value is set, shows a "Clear" item that
//                     resets the value to "". Use for optional fields; picking
//                     the selected option again keeps it (it never clears).
//   clearLabel      — label for the clear item. Defaults to "Clear".
//   className       — extra classes on the trigger
//   id              — id attached to the trigger (for label htmlFor)
//   ariaLabel       — accessible name for the trigger. Defaults to the
//                     placeholder when there is no id (a combobox doesn't take
//                     its name from its text, so without a <label htmlFor> or
//                     this it has none).
//   open, onOpenChange — control the popover from outside (a shortcut that
//                     opens it). Uncontrolled without them.
//   trigger         — element to open it from, instead of the default field
//   finalFocus      — ref to focus when it closes, instead of the trigger
export function Combobox({
  value,
  onChange,
  options,
  placeholder = "Select…",
  searchPlaceholder,
  emptyMessage = "No matches.",
  allowCustomValue = false,
  clearable = false,
  clearLabel = "Clear",
  disabled = false,
  className,
  id,
  ariaLabel,
  open: openProp,
  onOpenChange,
  trigger,
  finalFocus,
}) {
  const [openState, setOpenState] = useState(false);
  const [search, setSearch] = useState("");
  const open = openProp ?? openState;
  const setOpen = onOpenChange ?? setOpenState;

  const normalized = (options || []).map((o) =>
    typeof o === "string" ? { value: o, label: o } : o
  );
  const exactMatch = normalized.some(
    (o) => o.value.toLowerCase() === search.toLowerCase()
  );

  function select(next) {
    if (next !== value) onChange(next);
    setSearch("");
    setOpen(false);
  }

  function pickCustom() {
    onChange(search);
    setSearch("");
    setOpen(false);
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={trigger ?? (
          <button
            id={id}
            type="button"
            role="combobox"
            aria-label={ariaLabel ?? (id ? undefined : placeholder)}
            aria-expanded={open}
            disabled={disabled}
            className={cn(
              "flex h-8 pointer-coarse:min-h-10 w-full min-w-0 items-center justify-between gap-1.5 rounded-md border border-input bg-transparent pr-2 pl-2.5 text-left text-control outline-none transition-colors focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 aria-expanded:border-ring dark:bg-input/30 dark:hover:bg-input/50",
              !value && "text-muted-foreground",
              className
            )}
          >
            <span className="truncate">
              {value
                ? normalized.find((o) => o.value === value)?.label ?? value
                : placeholder}
            </span>
            <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
          </button>
        )}
      />
      <PopoverContent align="start" className="min-w-(--anchor-width) p-0" finalFocus={finalFocus}>
        <Command>
          <CommandInput
            autoFocus
            placeholder={searchPlaceholder ?? `Search…`}
            value={search}
            onValueChange={setSearch}
          />
          <CommandList>
            <CommandEmpty>
              {allowCustomValue && search ? (
                <button
                  type="button"
                  className="w-full px-2 py-1.5 text-left text-control hover:bg-accent hover:text-accent-foreground"
                  onClick={pickCustom}
                >
                  Use "<span className="font-medium">{search}</span>"
                </button>
              ) : (
                emptyMessage
              )}
            </CommandEmpty>
            <CommandGroup>
              {clearable && value && !search && (
                <CommandItem
                  value="__clear__"
                  onSelect={() => select("")}
                  className="text-muted-foreground"
                >
                  {clearLabel}
                </CommandItem>
              )}
              {allowCustomValue && !exactMatch && search && (
                <CommandItem
                  value={`__use__${search}`}
                  onSelect={pickCustom}
                  className="text-muted-foreground"
                >
                  Use "<span className="font-medium text-foreground">{search}</span>"
                </CommandItem>
              )}
              {normalized.map((o) => (
                <CommandItem
                  key={o.value}
                  value={o.value}
                  onSelect={() => select(o.value)}
                  data-checked={value === o.value ? "true" : undefined}
                >
                  {o.label}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
