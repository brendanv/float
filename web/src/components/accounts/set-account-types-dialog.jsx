import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ledgerClient } from "@/client.js";
import { AccountSection } from "@/gen/float/v1/ledger_pb.js";
import { invalidateLedgerQueries } from "@/query-keys.js";
import { splitAccount } from "@/lib/accounts.js";
import { planAccountTypes } from "@/lib/account-kinds.js";
import { countLabel } from "@/format.js";
import { Account } from "@/components/account.jsx";
import { ErrorBanner } from "@/components/error-banner.jsx";
import { Eyebrow } from "@/components/page.jsx";
import { Button } from "@/components/ui/button";
import { Form } from "@/components/ui/form";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import {
  ResponsiveDialog,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/ui/responsive-dialog";

const SECTIONS = [
  { section: AccountSection.ASSETS, title: "Assets", glyph: "asset" },
  { section: AccountSection.LIABILITIES, title: "Liabilities", glyph: "liability" },
];

// SetAccountTypesDialog classifies every asset and liability account without
// a type at once, starting from types suggested by their names. Nothing is
// saved until the user confirms. `plan` is planAccountTypes's input without
// the choices; `kinds` is the whole catalog.
export function SetAccountTypesDialog({ open, onOpenChange, plan, kinds }) {
  return (
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent size="md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>Set account types</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            These accounts have no type yet. Suggestions come from their names; nothing is saved
            until you confirm.
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <SetAccountTypesForm plan={plan} kinds={kinds} onClose={() => onOpenChange(false)} />
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

function SetAccountTypesForm({ plan, kinds, onClose }) {
  const queryClient = useQueryClient();
  const [choices, setChoices] = useState(() => new Map());
  const rows = planAccountTypes({ ...plan, choices });
  const updates = rows.filter((r) => r.kind).map((r) => ({ account: r.name, kind: r.kind }));

  const mutation = useMutation({
    mutationFn: () => ledgerClient.updateAccountMetadata({ updates }),
    onSuccess: () => {
      invalidateLedgerQueries(queryClient);
      onClose();
    },
  });

  function handleSubmit(e) {
    e.preventDefault();
    mutation.mutate();
  }

  return (
    <Form onSubmit={handleSubmit}>
      {mutation.error && <ErrorBanner error={mutation.error} />}
      {SECTIONS.map(({ section, title, glyph }) => {
        const sectionRows = rows.filter((r) => r.section === section);
        if (sectionRows.length === 0) return null;
        return (
          <section key={section} aria-label={title} className="flex flex-col">
            <Eyebrow className="border-b border-border pb-1.5">{title}</Eyebrow>
            {sectionRows.map((row) => (
              <div
                key={row.name}
                data-slot="account-type-row"
                className="flex min-h-11 items-center gap-3 border-b border-border py-1.5"
              >
                <div className="flex min-w-0 flex-1 flex-col">
                  <Account name={row.name} variant="path" type={glyph} />
                  {row.covers > 0 && (
                    <span className="pl-[13px] text-[12.5px] text-faint">
                      and {countLabel(row.covers, "sub-account")}
                    </span>
                  )}
                </div>
                <NativeSelect
                  aria-label={`Type of ${row.name}`}
                  className="w-36 shrink-0"
                  value={row.kind}
                  onChange={(e) => {
                    const kind = e.target.value;
                    setChoices((prev) => new Map(prev).set(row.name, kind));
                  }}
                >
                  <NativeSelectOption value="">
                    {row.inheritsFrom ? `Same as ${splitAccount(row.inheritsFrom).leaf}` : "Not set"}
                  </NativeSelectOption>
                  {kinds.filter((k) => k.section === section).map((k) => (
                    <NativeSelectOption key={k.slug} value={k.slug}>{k.label}</NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            ))}
          </section>
        );
      })}
      <ResponsiveDialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>Cancel</Button>
        <Button
          type="submit"
          disabled={updates.length === 0}
          isLoading={mutation.isPending}
          loadingText="Saving…"
        >
          {updates.length > 0 ? `Save ${countLabel(updates.length, "type")}` : "Save types"}
        </Button>
      </ResponsiveDialogFooter>
    </Form>
  );
}
