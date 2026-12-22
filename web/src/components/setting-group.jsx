import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// SettingGroups stacks setting rows with hairlines between them.
export function SettingGroups({ children }) {
  return <div className="flex flex-col divide-y divide-border">{children}</div>;
}

// SettingGroup is one setting row: name and explanation on the left (above
// on phones), controls on the right.
export function SettingGroup({ title, description, children }) {
  return (
    <div
      data-slot="setting"
      className="grid gap-x-10 gap-y-3 py-4 first:pt-1 md:grid-cols-[minmax(0,16rem)_minmax(0,1fr)]"
    >
      <div className="flex flex-col gap-1">
        <h3 className="text-body font-medium">{title}</h3>
        {description && <p className="text-control text-muted-foreground">{description}</p>}
      </div>
      <div className="flex min-w-0 max-w-xl flex-col items-start gap-3 *:max-w-full [&>form]:w-full">{children}</div>
    </div>
  );
}

// ConfigState is the quiet state line of a setting: an accent dot when it is
// set, a hollow ink-3 dot when it is not.
export function ConfigState({ on = false, children }) {
  return (
    <p className={cn("flex flex-wrap items-center gap-x-2 gap-y-1 text-control", !on && "text-muted-foreground")}>
      <span
        aria-hidden="true"
        className={cn("size-2 shrink-0 rounded-full", on ? "bg-primary" : "border border-faint")}
      />
      {children}
    </p>
  );
}

export function Saved({ children }) {
  return <p role="status" className="text-control text-foreground">{children}</p>;
}

// ClearButton is a destructive "Clear …" action: a ghost button in below tone.
export function ClearButton({ children, ...props }) {
  return (
    <Button variant="destructive-ghost" size="sm" className="-ml-2" {...props}>
      {children}
    </Button>
  );
}
