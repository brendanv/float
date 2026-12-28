import { Check, Clock, Pencil, Search } from "lucide-react";
import { filterAndSortAccountNames } from "@/lib/accounts.js";
import { isUnknownAccount, sourcePosting } from "@/lib/focus-card.js";
import { isIncome } from "@/lib/transactions.js";
import { cn, ON_ACCENT } from "@/lib/utils";
import { Account } from "../account.jsx";
import { Amount } from "../amount.jsx";
import { ErrorBanner } from "../error-banner.jsx";
import { Kbd } from "../kbd.jsx";
import { Eyebrow } from "../page.jsx";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Combobox } from "@/components/ui/combobox";

// The review page's card: one transaction and what can be done with it. `view`
// is its cardView (lib/focus-card.js).

const ROW = "flex min-h-10 w-full items-center gap-3 rounded-md border px-3 py-1.5 text-left text-control outline-none transition-colors focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring/50 disabled:opacity-50";
// Key hints are for keyboards; touch devices get swipe hints instead.
const KEY_HINT = "w-5 shrink-0 text-center pointer-coarse:hidden";

// cardDate is "Fri, Mar 27", with the year when it isn't this one.
function cardDate(date) {
  const [y, m, d] = date.split("-").map(Number);
  const year = y === new Date().getFullYear() ? undefined : "numeric";
  return new Date(y, m - 1, d).toLocaleDateString("en-US", { weekday: "short", month: "short", day: "numeric", year });
}

function Summary({ tx }) {
  const source = sourcePosting(tx);
  return (
    <>
      <div className="flex items-center justify-between gap-4 text-control text-muted-foreground">
        <span className="shrink-0">{cardDate(tx.date)}</span>
        {source && <Account name={source.account} variant="path" />}
      </div>
      <div className="flex flex-col items-center gap-2 py-3 text-center">
        <Amount value={source?.amounts ?? []} size="display" tone={isIncome(tx) ? "inflow" : "auto"} signed />
        <div className="flex max-w-full flex-col gap-0.5 break-words">
          <span className="text-heading font-medium">{tx.payee || tx.description || "No description"}</span>
          {tx.payee && tx.note && <span className="text-control text-muted-foreground">{tx.note}</span>}
        </div>
      </div>
    </>
  );
}

function ListHeading({ label, status }) {
  return (
    <div className="flex items-baseline justify-between gap-4">
      <Eyebrow>{label}</Eyebrow>
      <span className="text-[12.5px] text-muted-foreground">{status}</span>
    </div>
  );
}

function CategoryRow({ row, number, selected, disabled, onPick }) {
  return (
    <button
      type="button"
      data-slot="category-row"
      aria-pressed={selected}
      aria-keyshortcuts={String(number)}
      disabled={disabled}
      onClick={() => onPick(row.account)}
      className={cn(ROW, selected ? cn("border-primary bg-accent", ON_ACCENT) : "border-input hover:bg-muted")}
    >
      <Kbd aria-hidden="true" className={KEY_HINT}>{number}</Kbd>
      {/* On a phone a long path pushes its source onto a second line. */}
      <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3">
        <Account name={row.account} variant="path" className="max-w-full" />
        <span className="ml-auto text-[12.5px] text-faint tabular-nums">{row.source}</span>
      </span>
    </button>
  );
}

// AccountSearch picks any open category account. Assets and liabilities are
// left out: they would make it a transfer, which only the editor can do.
function AccountSearch({ accounts, open, onOpenChange, finalFocus, disabled, onPick }) {
  const options = filterAndSortAccountNames(accounts, {
    excludePrefixes: ["assets", "asset", "liabilities", "liability"],
  })
    .filter((name) => !isUnknownAccount(name))
    .map((name) => ({ value: name, label: <Account name={name} variant="path" /> }));
  return (
    <Combobox
      open={open}
      onOpenChange={onOpenChange}
      finalFocus={finalFocus}
      value=""
      onChange={onPick}
      options={options}
      searchPlaceholder="Search accounts…"
      emptyMessage={
        <span className="block px-4">
          No category found. To use an asset or liability account, edit the transaction.
        </span>
      }
      trigger={
        <button
          type="button"
          disabled={disabled}
          aria-keyshortcuts="/"
          className={cn(ROW, "border-transparent text-muted-foreground hover:bg-muted hover:text-foreground")}
        >
          <Kbd aria-hidden="true" className={KEY_HINT}>/</Kbd>
          <Search aria-hidden="true" className="hidden size-4 shrink-0 pointer-coarse:block" />
          Search all accounts
        </button>
      }
    />
  );
}

function Categories({ view, disabled, onPick, search }) {
  return (
    <div role="group" aria-label="Category" className="flex flex-col gap-2">
      <ListHeading label="Category" status={view.status} />
      {view.rows.map((row, i) => (
        <CategoryRow
          key={row.account}
          row={row}
          number={i + 1}
          selected={row.account === view.selected}
          disabled={disabled}
          onPick={onPick}
        />
      ))}
      {view.empty && (
        <div className="py-1 text-control text-muted-foreground">
          <p>No suggestions. Search for an account.</p>
          {view.failure && <p className="text-[12.5px] break-words text-faint">{view.failure}</p>}
        </div>
      )}
      <AccountSearch {...search} disabled={disabled} onPick={onPick} />
    </div>
  );
}

// Postings stands in for the category of a split or an account transfer, which
// the full editor changes.
function Postings({ tx, canApprove }) {
  return (
    <div role="group" aria-label="Postings" className="flex flex-col gap-2">
      <ListHeading label="Postings" status={tx.postings.length > 2 ? "Split" : "Transfer"} />
      <ul className="flex flex-col divide-y divide-border text-control">
        {tx.postings.map((p, i) => (
          <li key={i} className="flex min-h-9 items-center justify-between gap-4 py-1.5">
            <Account name={p.account} variant="path" />
            <Amount value={p.amounts} className="shrink-0" />
          </li>
        ))}
      </ul>
      {!canApprove && (
        <p className="text-control text-muted-foreground">Edit it to replace the unknown account.</p>
      )}
    </div>
  );
}

// FocusCard's `search` is { accounts, open, onOpenChange, finalFocus } of the
// account list.
export function FocusCard({ ref, tx, view, error, disabled, canDefer, search, onPick, onApprove, onLater, onEdit }) {
  return (
    <Card
      ref={ref}
      data-slot="focus-card"
      role="group"
      aria-label="Transaction"
      // Focus rests here, so Enter means Approve. It has to be tabbable: a
      // closing dialog or popover would otherwise return focus to the first
      // guess, and Enter would pick that.
      tabIndex={0}
      className="gap-3 bg-popover px-4 outline-none animate-in fade-in-0 duration-150 motion-reduce:animate-none sm:px-5"
    >
      {error && <ErrorBanner error={error} />}
      <Summary tx={tx} />
      {view.hasCategory
        ? <Categories view={view} disabled={disabled} onPick={onPick} search={search} />
        : <Postings tx={tx} canApprove={view.canApprove} />}
      <div className="flex items-center gap-2 pt-1">
        <Button variant="outline" disabled={disabled || !canDefer} onClick={onLater}>
          <Clock data-icon="inline-start" /> Later
        </Button>
        <Button variant="ghost" disabled={disabled} onClick={onEdit}>
          <Pencil data-icon="inline-start" /> Edit
        </Button>
        <Button className="ml-auto" disabled={disabled || !view.canApprove} onClick={onApprove}>
          <Check data-icon="inline-start" /> Approve
        </Button>
      </div>
    </Card>
  );
}
