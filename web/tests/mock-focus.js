// Unreviewed transactions for the review page (/focus) and the suggestions
// SuggestCategories gives for them, newest first: one card of each kind.
export function usd(quantity) {
  return [{ commodity: "USD", quantity }];
}

// charge is an unreviewed two-posting transaction on the credit card.
export function charge(fid, date, description, quantity, account = "expenses:unknown") {
  return {
    fid,
    date,
    description,
    status: "",
    tags: {},
    postings: [
      { account, amounts: usd(quantity) },
      { account: "liabilities:creditcard", amounts: usd(`-${quantity}`) },
    ],
  };
}

export const model = (account, probability) => ({ account, source: "SUGGESTION_SOURCE_MODEL", probability });
export const history = (account, historyCount) => ({ account, source: "SUGGESTION_SOURCE_HISTORY", historyCount });
export const rule = (account) => ({ account, source: "SUGGESTION_SOURCE_RULE", ruleId: "a1a1a1a1" });

// A new merchant the model is sure about.
export const coffee = charge("f0c00001", "2026-03-27", "CORNER COFFEE 0042 SPRINGFIELD", "4.75");
// A merchant seen before.
export const grocer = charge("f0c00002", "2026-03-26", "GREEN GROCER #12", "61.20");
// A new merchant the model isn't sure about.
export const unsure = {
  ...charge("f0c00003", "2026-03-25", "Northside Supply | order 1881", "38.00"),
  payee: "Northside Supply",
  note: "order 1881",
  status: "Pending",
};
export const split = {
  fid: "f0c00004",
  date: "2026-03-24",
  description: "Warehouse Club | mixed run",
  payee: "Warehouse Club",
  note: "mixed run",
  status: "",
  tags: {},
  postings: [
    { account: "expenses:groceries", amounts: usd("70.00") },
    { account: "expenses:household", amounts: usd("30.00") },
    { account: "liabilities:creditcard", amounts: usd("-100.00") },
  ],
};
// Already has a real category; its posting comment and tag must survive edits.
export const power = {
  ...charge("f0c00005", "2026-03-23", "CITY POWER AND LIGHT", "88.10", "expenses:utilities"),
  tags: { home: "main" },
  comment: "paper bill",
};
power.postings[0].comment = "march, estimated";

export const focusTransactions = [coffee, grocer, unsure, split, power];

export const focusSuggestions = {
  [coffee.fid]: {
    confident: true,
    candidates: [
      model("expenses:dining", 0.94),
      model("expenses:groceries", 0.04),
      model("expenses:utilities", 0.001),
    ],
  },
  [grocer.fid]: {
    confident: true,
    candidates: [history("expenses:groceries", 12), history("expenses:dining", 1)],
  },
  [unsure.fid]: {
    confident: false,
    candidates: [model("expenses:utilities", 0.48), model("expenses:groceries", 0.31), model("expenses:dining", 0.12)],
  },
  [power.fid]: {
    confident: true,
    candidates: [history("expenses:utilities", 7), history("expenses:groceries", 1)],
  },
};
