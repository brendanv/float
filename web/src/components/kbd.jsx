import { cn } from "@/lib/utils";

// Kbd is a small key cap, e.g. next to the action its key triggers.
export function Kbd({ className, ...props }) {
  return (
    <kbd
      className={cn(
        "rounded-sm border border-input px-1 font-mono text-[10.5px] leading-4 font-normal text-faint",
        className,
      )}
      {...props}
    />
  );
}
