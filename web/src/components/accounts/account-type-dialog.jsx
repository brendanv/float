import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ledgerClient } from "@/client.js";
import { Liquidity } from "@/gen/float/v1/ledger_pb.js";
import { invalidateLedgerQueries } from "@/query-keys.js";
import { splitAccount } from "@/lib/accounts.js";
import { parentAccount } from "@/lib/account-kinds.js";
import { formatCurrency } from "@/format.js";
import { Account } from "@/components/account.jsx";
import { ErrorBanner } from "@/components/error-banner.jsx";
import { DEFAULT_COMMODITY } from "@/components/posting-fields.jsx";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Form, FormField } from "@/components/ui/form";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import {
  ResponsiveDialog,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/ui/responsive-dialog";

// AccountTypeDialog edits one account's type, liquidity and credit limit.
// - account: full name.
// - declaration: its AccountDeclaration, if declared (the values set on it).
// - inherited: what applies to its parent (see accountMetadataLookup).
// - kinds: the AccountKinds of its section.
export function AccountTypeDialog({ open, onOpenChange, ...props }) {
  return (
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent size="sm">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>Account type</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            Applies to sub-accounts too, unless they set their own. Balances don't change.
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <AccountTypeForm onClose={() => onOpenChange(false)} {...props} />
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

function AccountTypeForm({ account, declaration, inherited, kinds, onClose }) {
  const queryClient = useQueryClient();
  const savedKind = declaration?.kind ?? "";
  const savedLiquidity = declaration?.liquidity ?? Liquidity.UNSPECIFIED;
  const savedLimit = declaration?.creditLimit;

  const [kind, setKind] = useState(savedKind);
  const [liquid, setLiquid] = useState(
    savedLiquidity === Liquidity.UNSPECIFIED ? inherited.liquid : savedLiquidity === Liquidity.LIQUID,
  );
  const [limit, setLimit] = useState(savedLimit?.quantity ?? "");
  const [commodity, setCommodity] = useState(savedLimit?.commodity ?? "");

  const mutation = useMutation({
    mutationFn: (update) => ledgerClient.updateAccountMetadata({ updates: [update] }),
    onSuccess: () => {
      invalidateLedgerQueries(queryClient);
      onClose();
    },
  });

  const parent = splitAccount(parentAccount(account)).leaf;
  const labelOf = (slug) => kinds.find((k) => k.slug === slug)?.label ?? slug;
  // A limit set by hand on another type stays editable.
  const showLimit = (kind || inherited.kind) === "credit-card" || limit !== "";

  function handleKindChange(slug) {
    setKind(slug);
    setLiquid(slug ? kinds.find((k) => k.slug === slug)?.defaultLiquid ?? false : inherited.liquid);
    if ((slug || inherited.kind) !== "credit-card") setLimit("");
  }

  function handleSubmit(e) {
    e.preventDefault();
    const update = { account };
    if (kind !== savedKind) update.kind = kind;

    // With a type of its own the account states its liquidity too. Without,
    // it only needs to when it differs from the parent's.
    let liquidity = liquid ? Liquidity.LIQUID : Liquidity.NOT_LIQUID;
    if (!kind && liquid === inherited.liquid) liquidity = Liquidity.UNSPECIFIED;
    if (kind !== savedKind || liquidity !== savedLiquidity) update.liquidity = liquidity;

    const quantity = limit.trim();
    const symbol = quantity && (commodity.trim() || DEFAULT_COMMODITY);
    if (quantity !== (savedLimit?.quantity ?? "") || symbol !== (savedLimit?.commodity ?? "")) {
      update.creditLimit = quantity ? { quantity, commodity: symbol } : {};
    }

    if (Object.keys(update).length === 1) onClose();
    else mutation.mutate(update);
  }

  return (
    <Form onSubmit={handleSubmit}>
      <Account name={account} variant="full" className="max-w-full" />
      {mutation.error && <ErrorBanner error={mutation.error} />}
      <FormField label="Type" htmlFor="account-kind">
        <NativeSelect
          id="account-kind"
          className="w-full"
          value={kind}
          onChange={(e) => handleKindChange(e.target.value)}
        >
          <NativeSelectOption value="">
            {inherited.kind ? `Same as ${parent} (${labelOf(inherited.kind)})` : "Not set"}
          </NativeSelectOption>
          {kinds.map((k) => (
            <NativeSelectOption key={k.slug} value={k.slug}>{k.label}</NativeSelectOption>
          ))}
          {savedKind && !kinds.some((k) => k.slug === savedKind) && (
            <NativeSelectOption value={savedKind}>{savedKind}</NativeSelectOption>
          )}
        </NativeSelect>
      </FormField>
      {showLimit && (
        <FormField
          label="Credit limit"
          htmlFor="account-credit-limit"
          hint="Optional"
          description={inherited.creditLimit
            ? `Leave empty to share the ${formatCurrency(inherited.creditLimit.quantity, inherited.creditLimit.commodity)} limit of ${parent}.`
            : undefined}
        >
          <div className="flex gap-2">
            <Input
              id="account-credit-limit"
              inputMode="decimal"
              autoComplete="off"
              className="tabular-nums"
              placeholder="0.00"
              value={limit}
              onChange={(e) => setLimit(e.target.value)}
            />
            <Input
              aria-label="Credit limit commodity"
              className="w-20 shrink-0"
              placeholder={DEFAULT_COMMODITY}
              value={commodity}
              onChange={(e) => setCommodity(e.target.value)}
            />
          </div>
        </FormField>
      )}
      <Label htmlFor="account-liquid" className="flex cursor-pointer items-start gap-2.5">
        <Checkbox id="account-liquid" checked={liquid} onCheckedChange={(c) => setLiquid(c === true)} />
        <span className="flex flex-col gap-1">
          Liquid
          <span className="leading-snug font-normal text-muted-foreground">
            Counts toward liquid net worth: money you can use, or owe, at short notice.
          </span>
        </span>
      </Label>
      <ResponsiveDialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>Cancel</Button>
        <Button type="submit" isLoading={mutation.isPending} loadingText="Saving…">Save</Button>
      </ResponsiveDialogFooter>
    </Form>
  );
}
