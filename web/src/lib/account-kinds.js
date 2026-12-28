// Account types ("kind" in the API; `type` is hledger's own type letter):
// looking up what applies to an account, and suggesting types from names.
import { ledgerClient } from "@/client.js";
import { AccountSection } from "@/gen/float/v1/ledger_pb.js";
import { queryKeys } from "@/query-keys.js";
import { accountType, accountTypeFromCode, splitAccount } from "./accounts.js";

const SECTION_BY_TYPE = { asset: AccountSection.ASSETS, liability: AccountSection.LIABILITIES };

// Top-level names that only say which section an account is in.
const SECTION_ROOT = /^(assets?|liabilit(y|ies))$/i;

const UNSET = { kind: "", liquid: false, creditLimit: undefined };

// accountKindsQuery is the React Query options object for the catalog.
export function accountKindsQuery() {
  return {
    queryKey: queryKeys.accountKinds(),
    queryFn: () => ledgerClient.listAccountKinds({}),
  };
}

// kindLabel returns a type's label; a slug that isn't in the catalog (from a
// hand-edited journal) is shown as it is.
export function kindLabel(kinds, slug) {
  return kinds.find((k) => k.slug === slug)?.label ?? slug;
}

export function parentAccount(name) {
  return splitAccount(name).parents.slice(0, -1);
}

// accountMetadataLookup returns a function giving the { kind, liquid,
// creditLimit } that apply to an account, from ListAccounts. A parent that is
// neither declared nor posted to isn't listed; it sets nothing itself, so what
// applies to its own parent applies to it.
export function accountMetadataLookup(accounts) {
  const byName = new Map(accounts.map((a) => [a.fullName, a]));
  return (name) => {
    for (let n = name; n; n = parentAccount(n)) {
      if (byName.has(n)) return byName.get(n);
    }
    return UNSET;
  };
}

// accountSectionLookup returns a function giving an account's AccountSection
// from its hledger type (its top-level name if it isn't listed), or undefined
// for accounts that are neither assets nor liabilities.
export function accountSectionLookup(accounts) {
  const byName = new Map(accounts.map((a) => [a.fullName, a.type]));
  return (name) => SECTION_BY_TYPE[accountTypeFromCode(byName.get(name)) ?? accountType(name)];
}

// Checked in order against the words of an account's last segment.
const NAME_HINTS = {
  [AccountSection.ASSETS]: [
    ["retirement", /\b(401 ?k|403 ?b|457 ?b|ira|roth|sep|tsp|rrsp|sipp|pension|retirement|superannuation)\b/],
    ["real-estate", /\b(house|home|condo|apartment|property|real estate|land)\b/],
    ["vehicle", /\b(cars?|autos?|vehicles?|trucks?|motorcycle|boat)\b/],
    ["investments", /\b(investments?|investing|brokerage|stocks?|bonds|etfs?|crypto|bitcoin)\b/],
    ["cash", /\b(checking|chequing|current|savings?|cash|bank|wallet|money market|cds?|paypal|venmo)\b/],
  ],
  [AccountSection.LIABILITIES]: [
    ["student-loan", /\bstudent\b/],
    ["mortgage", /\bmortgages?\b/],
    ["auto-loan", /\b(cars?|autos?|vehicles?|trucks?)\b/],
    ["credit-card", /\b(credit ?cards?|credit|cards?|cc|visa|mastercard|amex|discover)\b/],
    ["other-debt", /\b(loans?|debts?|heloc)\b/],
  ],
};

// suggestKind guesses a type from an account's last segment, or "" if nothing
// in it is telling: "assets:bank:RothIRA" → "retirement".
export function suggestKind(name, section) {
  const words = splitAccount(name).leaf
    .replace(/([a-z])([A-Z])/g, "$1 $2")
    .toLowerCase()
    .split(/[^\p{L}\p{N}]+/u)
    .join(" ");
  return NAME_HINTS[section]?.find(([, re]) => re.test(words))?.[0] ?? "";
}

// planAccountTypes lists the rows of the "Set account types" dialog: the
// asset and liability accounts without a type, each with its suggested or
// chosen one.
// - roots, children: the account tree (names).
// - kindOf(name), sectionOf(name): what applies now.
// - isUsed(name): whether the account itself has postings.
// - choices: Map of name → kind the user picked ("" = none).
//
// Sub-accounts inherit a type, so one covered by a row above it gets no row of
// its own unless its name suggests a different type; `covers` counts them.
// A type is only suggested where some account would get it.
export function planAccountTypes({ roots, children, kindOf, sectionOf, isUsed, choices }) {
  const rows = [];

  // Returns how many accounts in name's subtree take their type from the
  // nearest row above it with one (above.name).
  function walk(name, above) {
    if (kindOf(name)) return 0;
    const kids = children.get(name) ?? [];
    const section = SECTION_ROOT.test(name) ? undefined : sectionOf(name);
    if (!section) {
      for (const kid of kids) walk(kid, above);
      return 0;
    }
    const counts = isUsed(name) || kids.length === 0;
    const choice = choices.get(name);
    const hint = suggestKind(name, section);
    const suggestion = hint !== above.kind && hint !== above.hint ? hint : "";
    const kind = choice ?? suggestion;
    const row = { name, section, kind, inheritsFrom: above.name, covers: 0 };

    if (kind) {
      const at = rows.push(row) - 1;
      for (const kid of kids) row.covers += walk(kid, { name, kind, hint: hint || above.hint });
      if (choice === undefined && row.covers === 0 && !counts) rows.splice(at, 1);
      return 0;
    }
    if (choice !== undefined || (counts && !above.name)) rows.push(row);
    let inherited = above.name && counts ? 1 : 0;
    for (const kid of kids) inherited += walk(kid, above);
    return inherited;
  }

  for (const root of roots) walk(root, {});
  return rows;
}
