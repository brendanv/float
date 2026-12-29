// Shared mock data and API interception helpers for screenshot tests.
// The Connect protocol sends POST requests with JSON bodies; responses are
// plain JSON objects matching the proto message shapes. Server-streaming RPCs
// must go through fulfillStream, which validates each message.
import { fromJson } from "@bufbuild/protobuf";
import { LedgerService } from "../src/gen/float/v1/ledger_pb.js";
import { mockNetWorthBreakdown, mockNetWorthReports } from "./mock-net-worth.js";
import { createDocumentStore, MOCK_IMPORT_CSV_ID, MOCK_STATEMENT_ID } from "./mock-documents.js";

export {
  mockDocuments,
  mockDocumentContent,
  MOCK_IMPORT_BATCH_ID,
  MOCK_IMPORT_CSV,
  MOCK_IMPORT_CSV_FIDS,
  MOCK_IMPORT_CSV_ID,
  MOCK_RECEIPT_ID,
  MOCK_STATEMENT_FIDS,
  MOCK_STATEMENT_ID,
  receiptPng,
  textPdf,
} from "./mock-documents.js";

const rpcMethods = new Map(LedgerService.methods.map((m) => [m.name, m]));

export const mockAccounts = [
  { name: "assets", fullName: "assets", type: "A" },
  { name: "checking", fullName: "assets:checking", type: "A", kind: "cash", liquid: true },
  { name: "savings", fullName: "assets:savings", type: "A" },
  { name: "liabilities", fullName: "liabilities", type: "L" },
  {
    name: "creditcard",
    fullName: "liabilities:creditcard",
    type: "L",
    kind: "credit-card",
    liquid: true,
    creditLimit: { commodity: "USD", quantity: "15000" },
  },
  { name: "expenses", fullName: "expenses", type: "X" },
  { name: "groceries", fullName: "expenses:groceries", type: "X" },
  { name: "dining", fullName: "expenses:dining", type: "X" },
  { name: "utilities", fullName: "expenses:utilities", type: "X" },
  { name: "income", fullName: "income", type: "R" },
  { name: "salary", fullName: "income:salary", type: "R" },
  { name: "investments", fullName: "assets:investments", type: "A" },
  { name: "aapl", fullName: "assets:investments:aapl", type: "A" },
  // Closed account (and a sub-account inheriting the closed tag).
  { name: "oldbank", fullName: "assets:oldbank", type: "A", closed: true },
  { name: "checking", fullName: "assets:oldbank:checking", type: "A", closed: true },
];

export const mockBalanceRows = [
  {
    fullName: "assets",
    displayName: "assets",
    amounts: [{ commodity: "USD", quantity: "12450.00" }],
  },
  {
    fullName: "liabilities",
    displayName: "liabilities",
    amounts: [{ commodity: "USD", quantity: "-1230.00" }],
  },
  {
    fullName: "expenses",
    displayName: "expenses",
    amounts: [{ commodity: "USD", quantity: "1840.00" }],
  },
  {
    fullName: "income",
    displayName: "income",
    amounts: [{ commodity: "USD", quantity: "-5200.00" }],
  },
];

export const mockAccountBalanceRows = [
  {
    fullName: "assets:checking",
    displayName: "checking",
    amounts: [{ commodity: "USD", quantity: "8450.00" }],
  },
  {
    fullName: "assets:savings",
    displayName: "savings",
    amounts: [{ commodity: "USD", quantity: "4000.00" }],
  },
  {
    fullName: "liabilities:creditcard",
    displayName: "creditcard",
    amounts: [{ commodity: "USD", quantity: "-1230.00" }],
  },
];

export const mockExpenseBalanceRows = [
  {
    fullName: "expenses:rent",
    displayName: "rent",
    amounts: [{ commodity: "USD", quantity: "1500.00" }],
  },
  {
    fullName: "expenses:groceries",
    displayName: "groceries",
    amounts: [{ commodity: "USD", quantity: "450.00" }],
  },
  {
    fullName: "expenses:dining",
    displayName: "dining",
    amounts: [{ commodity: "USD", quantity: "210.00" }],
  },
  {
    fullName: "expenses:utilities",
    displayName: "utilities",
    amounts: [{ commodity: "USD", quantity: "175.00" }],
  },
  {
    fullName: "expenses:subscriptions",
    displayName: "subscriptions",
    amounts: [{ commodity: "USD", quantity: "57.43" }],
  },
  {
    fullName: "expenses:transport",
    displayName: "transport",
    amounts: [{ commodity: "USD", quantity: "57.45" }],
  },
  {
    fullName: "expenses:shopping",
    displayName: "shopping",
    amounts: [{ commodity: "USD", quantity: "34.99" }],
  },
];

export const mockRevenueBalanceRows = [
  {
    fullName: "income:salary",
    displayName: "income:salary",
    // Raw `hledger bal` reports revenue as a negative balance.
    amounts: [{ commodity: "USD", quantity: "-5200.00" }],
  },
];

// `hledger bal --tree type:AL` shape: tree order, leaf display names,
// indents, and a single-child parent elided into "liabilities:creditcard".
export const mockAccountTreeRows = [
  { fullName: "assets", displayName: "assets", indent: 0, amounts: [{ commodity: "USD", quantity: "12450.00" }] },
  { fullName: "assets:checking", displayName: "checking", indent: 1, amounts: [{ commodity: "USD", quantity: "6700.00" }] },
  { fullName: "assets:investments", displayName: "investments", indent: 1, amounts: [{ commodity: "USD", quantity: "1750.00" }] },
  { fullName: "assets:investments:aapl", displayName: "aapl", indent: 2, amounts: [{ commodity: "USD", quantity: "1750.00" }] },
  { fullName: "assets:savings", displayName: "savings", indent: 1, amounts: [{ commodity: "USD", quantity: "4000.00" }] },
  { fullName: "liabilities:creditcard", displayName: "liabilities:creditcard", indent: 0, amounts: [{ commodity: "USD", quantity: "-1230.00" }] },
];

// `hledger bal --tree` over every account type (Accounts page balances).
const mockExpenseTotal = mockExpenseBalanceRows
  .reduce((sum, r) => sum + parseFloat(r.amounts[0].quantity), 0)
  .toFixed(2);
export const mockFullAccountTreeRows = [
  ...mockAccountTreeRows,
  { fullName: "expenses", displayName: "expenses", indent: 0, amounts: [{ commodity: "USD", quantity: mockExpenseTotal }] },
  ...mockExpenseBalanceRows.map((r) => ({ ...r, indent: 1 })),
  ...mockRevenueBalanceRows.map((r) => ({ ...r, indent: 0 })),
];

export const mockTransactions = [
  {
    fid: "a1b2c3d4",
    date: "2026-03-25",
    description: "Whole Foods Market | weekly groceries",
    payee: "Whole Foods Market",
    note: "weekly groceries",
    status: "Pending",
    stripeTransactionId: "txn_3OxKLM2eZvKYlo2C0abc1234",
    postings: [
      {
        account: "expenses:groceries",
        amounts: [{ commodity: "USD", quantity: "87.43" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-87.43" }],
      },
    ],
    tags: { reimbursable: "" },

    documentIds: [MOCK_STATEMENT_ID],
  },
  {
    fid: "a1b2c3e0",
    date: "2026-03-25",
    description: "Costco | mixed run",
    payee: "Costco",
    note: "mixed run",
    status: "Pending",
    postings: [
      {
        account: "expenses:groceries",
        amounts: [{ commodity: "USD", quantity: "62.40" }],
      },
      {
        account: "expenses:household",
        amounts: [{ commodity: "USD", quantity: "31.10" }],
      },
      {
        account: "expenses:dining",
        amounts: [{ commodity: "USD", quantity: "12.25" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-105.75" }],
      },
    ],
    tags: {},
  },
  {
    fid: "a1b2c3d5",
    date: "2026-03-25",
    description: "Amazon | desk lamp",
    payee: "Amazon",
    note: "desk lamp",
    status: "Pending",
    stripeTransactionId: "txn_3OxKLM2eZvKYlo2C0def5678",
    postings: [
      {
        account: "expenses:shopping",
        amounts: [{ commodity: "USD", quantity: "34.99" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-34.99" }],
      },
    ],
    tags: { project: "home-office", reimbursable: "" },

    documentIds: [MOCK_STATEMENT_ID],
  },
  {
    fid: "b2c3d4e5",
    date: "2026-03-24",
    description: "Acme Corp | March salary",
    payee: "Acme Corp",
    note: "March salary",
    status: "Cleared",
    postings: [
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "5200.00" }],
      },
      {
        account: "income:salary",
        amounts: [{ commodity: "USD", quantity: "-5200.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "c3d4e5f6",
    date: "2026-03-22",
    description: "Chipotle | lunch",
    payee: "Chipotle",
    note: "lunch",
    status: "Pending",
    postings: [
      {
        account: "expenses:dining",
        amounts: [{ commodity: "USD", quantity: "14.75" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-14.75" }],
      },
    ],
    tags: {},
  },
  {
    fid: "c3d4e5f7",
    date: "2026-03-22",
    description: "Starbucks | morning coffee",
    payee: "Starbucks",
    note: "morning coffee",
    status: "Cleared",
    postings: [
      {
        account: "expenses:dining",
        amounts: [{ commodity: "USD", quantity: "6.50" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-6.50" }],
      },
    ],
    tags: {},
  },
  {
    fid: "c3d4e5f8",
    date: "2026-03-22",
    description: "Metro Transit",
    status: "Cleared",
    postings: [
      {
        account: "expenses:transport",
        amounts: [{ commodity: "USD", quantity: "3.25" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-3.25" }],
      },
    ],
    tags: {},
  },
  {
    fid: "d4e5f6g7",
    date: "2026-03-20",
    description: "Electric Bill",
    status: "Cleared",
    postings: [
      {
        account: "expenses:utilities",
        amounts: [{ commodity: "USD", quantity: "95.00" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-95.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "u1v2w3x4",
    date: "2026-03-19",
    description: "Unknown Merchant",
    status: "Cleared",
    postings: [
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-25.00" }],
      },
      {
        account: "expenses:unknown",
        amounts: [{ commodity: "USD", quantity: "25.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "u5v6w7x8",
    date: "2026-03-18",
    description: "Cash Withdrawal",
    status: "Cleared",
    postings: [
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-100.00" }],
      },
      {
        account: "expenses:unknown",
        amounts: [{ commodity: "USD", quantity: "100.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "u9v0w1x2",
    date: "2026-03-16",
    description: "Unknown Merchant",
    status: "Cleared",
    postings: [
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-38.50" }],
      },
      {
        account: "expenses:unknown",
        amounts: [{ commodity: "USD", quantity: "38.50" }],
      },
    ],
    tags: {},
  },
  {
    fid: "o5p6q7r8",
    date: "2026-03-19",
    description: "Fidelity | buy AAPL",
    payee: "Fidelity",
    note: "buy AAPL",
    status: "Cleared",
    postings: [
      {
        account: "assets:investments:aapl",
        amounts: [
          {
            commodity: "AAPL",
            quantity: "10",
            cost: { commodity: "USD", quantity: "175.00", isTotal: false },
          },
        ],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-1750.00" }],
        balanceAssertion: { amount: { commodity: "USD", quantity: "5250.00" } },
      },
    ],
    tags: {},
  },
  {
    fid: "e5f6g7h8",
    date: "2026-03-18",
    description: "Whole Foods Market | produce run",
    payee: "Whole Foods Market",
    note: "produce run",
    status: "Pending",
    postings: [
      {
        account: "expenses:groceries",
        amounts: [{ commodity: "USD", quantity: "62.18" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-62.18" }],
      },
    ],
    tags: {},
  },
  {
    fid: "f6g7h8i9",
    date: "2026-03-15",
    description: "Rent Payment",
    status: "Cleared",
    postings: [
      {
        account: "expenses:rent",
        amounts: [{ commodity: "USD", quantity: "1500.00" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-1500.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "g7h8i9j0",
    date: "2026-03-14",
    description: "Netflix",
    status: "Cleared",
    postings: [
      {
        account: "expenses:subscriptions",
        amounts: [{ commodity: "USD", quantity: "17.99" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-17.99" }],
      },
    ],
    tags: { auto: "yes" },
  },
  {
    fid: "h8i9j0k1",
    date: "2026-03-12",
    description: "Gas Station",
    status: "Cleared",
    postings: [
      {
        account: "expenses:transport",
        amounts: [{ commodity: "USD", quantity: "54.20" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-54.20" }],
      },
    ],
    tags: {},
  },
  {
    fid: "i9j0k1l2",
    date: "2026-03-10",
    description: "Target | household supplies",
    payee: "Target",
    note: "household supplies",
    status: "Cleared",
    postings: [
      {
        account: "expenses:household",
        amounts: [{ commodity: "USD", quantity: "43.57" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-43.57" }],
      },
    ],
    tags: { reimbursable: "" },
  },
  {
    fid: "j0k1l2m3",
    date: "2026-03-08",
    description: "Spotify",
    status: "Cleared",
    postings: [
      {
        account: "expenses:subscriptions",
        amounts: [{ commodity: "USD", quantity: "10.99" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-10.99" }],
      },
    ],
    tags: { auto: "yes" },
  },
  {
    fid: "k1l2m3n4",
    date: "2026-03-07",
    description: "Chipotle | team lunch",
    payee: "Chipotle",
    note: "team lunch",
    status: "Cleared",
    postings: [
      {
        account: "expenses:dining",
        amounts: [{ commodity: "USD", quantity: "38.50" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-38.50" }],
      },
    ],
    tags: { reimbursable: "" },
  },
  {
    fid: "l2m3n4o5",
    date: "2026-03-05",
    description: "Internet Bill",
    status: "Cleared",
    postings: [
      {
        account: "expenses:utilities",
        amounts: [{ commodity: "USD", quantity: "79.99" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-79.99" }],
      },
    ],
    tags: {},
  },
  {
    fid: "m3n4o5p6",
    date: "2026-03-03",
    description: "Whole Foods Market | weekly shop",
    payee: "Whole Foods Market",
    note: "weekly shop",
    status: "Pending",
    postings: [
      {
        account: "expenses:groceries",
        amounts: [{ commodity: "USD", quantity: "91.33" }],
      },
      {
        account: "liabilities:creditcard",
        amounts: [{ commodity: "USD", quantity: "-91.33" }],
      },
    ],
    tags: {},
  },
  {
    fid: "n4o5p6q7",
    date: "2026-03-01",
    description: "Phone Bill",
    status: "Cleared",
    postings: [
      {
        account: "expenses:utilities",
        amounts: [{ commodity: "USD", quantity: "45.00" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-45.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "l1o2t3a4",
    date: "2026-01-15",
    description: "Buy AAPL",
    status: "Cleared",
    postings: [
      {
        account: "assets:investments:aapl",
        amounts: [
          {
            commodity: "AAPL",
            quantity: "10",
            costBasis: { cost: { commodity: "USD", quantity: "175.00" } },
          },
        ],
        lotRole: "acquire",
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-1750.00" }],
      },
    ],
    tags: {},
  },
  {
    fid: "l5o6t7s8",
    date: "2026-03-20",
    description: "Sell AAPL",
    status: "Cleared",
    postings: [
      {
        account: "assets:investments:aapl",
        amounts: [
          {
            commodity: "AAPL",
            quantity: "-4",
            costBasis: { date: "2026-01-15" },
            cost: { commodity: "USD", quantity: "190.00", isTotal: false },
          },
        ],
        lotRole: "dispose",
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "760.00" }],
      },
      {
        account: "income:capital-gains",
        amounts: [{ commodity: "USD", quantity: "-60.00" }],
        lotRole: "gain",
        generated: true,
      },
    ],
    tags: {},
  },
];

// Transfer sides through equity:transfers with no matching other side
// (FindUnmatchedTransfers). Not returned by default; pass
// `unmatchedTransfers: mockUnmatchedTransfers` to mockLedgerApi.
export const mockUnmatchedTransfers = [
  {
    status: "recent",
    amount: { commodity: "USD", quantity: "250.00" },
    route: "equity:transfers:Checking-Savings",
    expectedAccounts: ["assets:savings"],
    transaction: {
      fid: "f1e2d3c4",
      date: "2026-03-27",
      description: "Online transfer to savings",
      postings: [
        { account: "assets:checking", amounts: [{ commodity: "USD", quantity: "-250.00" }] },
        { account: "equity:transfers:Checking-Savings", amounts: [{ commodity: "USD", quantity: "250.00" }] },
      ],
    },
  },
  {
    status: "missing",
    amount: { commodity: "USD", quantity: "-842.18" },
    route: "equity:transfers:Checking-Cards",
    expectedAccounts: ["assets:checking"],
    transaction: {
      fid: "f1e2d3c5",
      date: "2026-03-04",
      description: "Payment thank you",
      importBatchId: "stripe/2026-03-05-a1b2c3d4",
      postings: [
        { account: "liabilities:creditcard", amounts: [{ commodity: "USD", quantity: "842.18" }] },
        { account: "equity:transfers:Checking-Cards", amounts: [{ commodity: "USD", quantity: "-842.18" }] },
      ],
    },
  },
  {
    status: "missing",
    amount: { commodity: "USD", quantity: "100.00" },
    route: "equity:transfers:Checking-Cards",
    expectedAccounts: ["liabilities:creditcard", "liabilities:travelcard"],
    transaction: {
      fid: "f1e2d3c6",
      date: "2026-02-14",
      description: "Card autopay",
      postings: [
        { account: "assets:checking", amounts: [{ commodity: "USD", quantity: "-100.00" }] },
        { account: "equity:transfers:Checking-Cards", amounts: [{ commodity: "USD", quantity: "100.00" }] },
      ],
    },
  },
  {
    status: "missing",
    amount: { commodity: "USD", quantity: "20.00" },
    route: "equity:transfers",
    transaction: {
      fid: "f1e2d3c7",
      date: "2026-01-09",
      description: "Transfer to Venmo",
      postings: [
        { account: "assets:checking", amounts: [{ commodity: "USD", quantity: "-20.00" }] },
        { account: "equity:transfers", amounts: [{ commodity: "USD", quantity: "20.00" }] },
      ],
    },
  },
];

export const mockLots = [
  {
    account: "assets:investments:aapl",
    lotName: "2026-01-15",
    date: "2026-01-15",
    label: "",
    units: { commodity: "AAPL", quantity: "6" },
    unitCost: { commodity: "USD", quantity: "175.00" },
    totalCost: [{ commodity: "USD", quantity: "1050.00" }],
  },
  {
    account: "assets:investments:aapl",
    lotName: "2026-02-10, \"drip\"",
    date: "2026-02-10",
    label: "drip",
    units: { commodity: "AAPL", quantity: "2.5" },
    unitCost: { commodity: "USD", quantity: "182.40" },
    totalCost: [{ commodity: "USD", quantity: "456.00" }],
  },
  {
    account: "assets:investments:vti",
    lotName: "2025-11-03",
    date: "2025-11-03",
    label: "",
    units: { commodity: "VTI", quantity: "12" },
    unitCost: { commodity: "USD", quantity: "245.10" },
    totalCost: [{ commodity: "USD", quantity: "2941.20" }],
  },
  {
    account: "assets:investments:vti",
    lotName: "2026-02-28, \"rebalance\"",
    date: "2026-02-28",
    label: "rebalance",
    units: { commodity: "VTI", quantity: "5" },
    unitCost: { commodity: "USD", quantity: "258.75" },
    totalCost: [{ commodity: "USD", quantity: "1293.75" }],
  },
];

export const mockPrices = [
  {
    pid: "a1b2c3d4",
    date: "2026-01-02",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "182.63" },
  },
  {
    pid: "b2c3d4e5",
    date: "2026-01-02",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "425.22" },
  },
  {
    pid: "b2c3d4e6",
    date: "2026-01-02",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "193.45" },
  },
  {
    pid: "c3d4e5f6",
    date: "2026-02-03",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "188.44" },
  },
  {
    pid: "d4e5f6a7",
    date: "2026-02-03",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "415.10" },
  },
  {
    pid: "d4e5f6a8",
    date: "2026-02-03",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "197.82" },
  },
  {
    pid: "e5f6a7b8",
    date: "2026-03-01",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "178.50" },
  },
  {
    pid: "f6a7b8c9",
    date: "2026-03-01",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "398.75" },
  },
  {
    pid: "f6a7b8ca",
    date: "2026-03-01",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "185.20" },
  },
  {
    pid: "g7b8c9d1",
    date: "2026-03-15",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "181.10" },
  },
  {
    pid: "g7b8c9d2",
    date: "2026-03-15",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "402.30" },
  },
  {
    pid: "g7b8c9d3",
    date: "2026-03-15",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "187.65" },
  },
  {
    pid: "h8c9d1e2",
    date: "2026-04-01",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "175.90" },
  },
  {
    pid: "h8c9d1e3",
    date: "2026-04-01",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "391.44" },
  },
  {
    pid: "h8c9d1e4",
    date: "2026-04-01",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "180.11" },
  },
  {
    pid: "i9d1e2f3",
    date: "2026-04-15",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "172.30" },
  },
  {
    pid: "i9d1e2f4",
    date: "2026-04-15",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "385.60" },
  },
  {
    pid: "i9d1e2f5",
    date: "2026-04-15",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "176.40" },
  },
  {
    pid: "j1e2f3g4",
    date: "2026-05-01",
    commodity: "AAPL",
    price: { commodity: "USD", quantity: "179.88" },
  },
  {
    pid: "j1e2f3g5",
    date: "2026-05-01",
    commodity: "MSFT",
    price: { commodity: "USD", quantity: "412.77" },
  },
  {
    pid: "j1e2f3g6",
    date: "2026-05-01",
    commodity: "GOOG",
    price: { commodity: "USD", quantity: "184.32" },
  },
];

export const mockNetWorthSnapshots = [
  {
    date: "2025-04-01",
    assets: [{ commodity: "USD", quantity: "9200.00" }],
    liabilities: [{ commodity: "USD", quantity: "1100.00" }],
    netWorth: [{ commodity: "USD", quantity: "8100.00" }],
  },
  {
    date: "2025-05-01",
    assets: [{ commodity: "USD", quantity: "9450.00" }],
    liabilities: [{ commodity: "USD", quantity: "1050.00" }],
    netWorth: [{ commodity: "USD", quantity: "8400.00" }],
  },
  {
    date: "2025-06-01",
    assets: [{ commodity: "USD", quantity: "9600.00" }],
    liabilities: [{ commodity: "USD", quantity: "1000.00" }],
    netWorth: [{ commodity: "USD", quantity: "8600.00" }],
  },
  {
    date: "2025-07-01",
    assets: [{ commodity: "USD", quantity: "9800.00" }],
    liabilities: [{ commodity: "USD", quantity: "980.00" }],
    netWorth: [{ commodity: "USD", quantity: "8820.00" }],
  },
  {
    date: "2025-08-01",
    assets: [{ commodity: "USD", quantity: "10100.00" }],
    liabilities: [{ commodity: "USD", quantity: "950.00" }],
    netWorth: [{ commodity: "USD", quantity: "9150.00" }],
  },
  {
    date: "2025-09-01",
    assets: [{ commodity: "USD", quantity: "10350.00" }],
    liabilities: [{ commodity: "USD", quantity: "920.00" }],
    netWorth: [{ commodity: "USD", quantity: "9430.00" }],
  },
  {
    date: "2025-10-01",
    assets: [{ commodity: "USD", quantity: "10600.00" }],
    liabilities: [{ commodity: "USD", quantity: "900.00" }],
    netWorth: [{ commodity: "USD", quantity: "9700.00" }],
  },
  {
    date: "2025-11-01",
    assets: [{ commodity: "USD", quantity: "10850.00" }],
    liabilities: [{ commodity: "USD", quantity: "870.00" }],
    netWorth: [{ commodity: "USD", quantity: "9980.00" }],
  },
  {
    date: "2025-12-01",
    assets: [{ commodity: "USD", quantity: "11100.00" }],
    liabilities: [{ commodity: "USD", quantity: "840.00" }],
    netWorth: [{ commodity: "USD", quantity: "10260.00" }],
  },
  {
    date: "2026-01-01",
    assets: [{ commodity: "USD", quantity: "11500.00" }],
    liabilities: [{ commodity: "USD", quantity: "1230.00" }],
    netWorth: [{ commodity: "USD", quantity: "10270.00" }],
  },
  {
    date: "2026-02-01",
    assets: [{ commodity: "USD", quantity: "11800.00" }],
    liabilities: [{ commodity: "USD", quantity: "1230.00" }],
    netWorth: [{ commodity: "USD", quantity: "10570.00" }],
  },
  {
    date: "2026-03-01",
    assets: [{ commodity: "USD", quantity: "12450.00" }],
    liabilities: [{ commodity: "USD", quantity: "1230.00" }],
    netWorth: [{ commodity: "USD", quantity: "11220.00" }],
  },
];

// The same net worth by account type: only assets:checking and
// liabilities:creditcard have one in mockAccounts.
const CHECKING = 6700 / 12450;
export const mockNetWorth = {
  rows: [
    ["ASSETS", "cash", ({ month }) => CHECKING * snapshotAt("assets", month)],
    ["ASSETS", "", ({ month }) => (1 - CHECKING) * snapshotAt("assets", month)],
    ["LIABILITIES", "credit-card", ({ month }) => snapshotAt("liabilities", month)],
  ],
  liquid: { cash: 1, "credit-card": -1 },
};

// snapshotAt reads mockNetWorthSnapshots `month` months before (negative) the
// last one, on a line between two month ends.
function snapshotAt(field, month) {
  const last = mockNetWorthSnapshots.length - 1;
  const at = Math.min(Math.max(last + month, 0), last);
  const value = (i) => parseFloat(mockNetWorthSnapshots[i][field][0].quantity);
  const i = Math.min(Math.floor(at), last - 1);
  return value(i) + (at - i) * (value(i + 1) - value(i));
}

// The credit limit and balance of liabilities:creditcard in mockAccounts.
export const mockCreditUtilization = {
  utilization: [
    {
      limit: { commodity: "USD", quantity: "15000" },
      used: [{ commodity: "USD", quantity: "1230.00" }],
      lines: [
        {
          account: "liabilities:creditcard",
          limit: { commodity: "USD", quantity: "15000" },
          accounts: [{ account: "liabilities:creditcard", used: [{ commodity: "USD", quantity: "1230.00" }] }],
        },
      ],
    },
  ],
};

export const mockBankProfiles = [
  { name: "Chase Checking", rulesFile: "rules/chase.rules" },
  { name: "Capital One Visa", rulesFile: "rules/capitalone.rules" },
];

export const mockAccountRegisterRows = [
  {
    fid: "b2c3d4e5",
    date: "2026-03-24",
    description: "Acme Corp | March salary",
    payee: "Acme Corp",
    note: "March salary",
    status: "Cleared",
    otherAccounts: ["income:salary"],
    change: [{ commodity: "USD", quantity: "5200.00" }],
    runningTotal: [{ commodity: "USD", quantity: "5200.00" }],
    tags: {},
  },
  {
    fid: "c3d4e5f8",
    date: "2026-03-22",
    description: "Metro Transit",
    status: "Cleared",
    stripeTransactionId: "txn_3OxKLM2eZvKYlo2C0ghi9012",
    otherAccounts: ["expenses:transport"],
    change: [{ commodity: "USD", quantity: "-3.25" }],
    runningTotal: [{ commodity: "USD", quantity: "5196.75" }],
    tags: { reimbursable: "" },
  },
  {
    fid: "d4e5f6g7",
    date: "2026-03-20",
    description: "Electric Bill",
    status: "Cleared",
    otherAccounts: ["expenses:utilities"],
    change: [{ commodity: "USD", quantity: "-95.00" }],
    runningTotal: [{ commodity: "USD", quantity: "5101.75" }],
    tags: {},
  },
  {
    fid: "e5f6g7h9",
    date: "2026-03-15",
    description: "Grocery Store",
    status: "Cleared",
    otherAccounts: ["expenses:groceries"],
    change: [{ commodity: "USD", quantity: "-62.18" }],
    runningTotal: [{ commodity: "USD", quantity: "5039.57" }],
    tags: { category: "food", reimbursable: "" },
  },
  {
    fid: "f6g7h8i9",
    date: "2026-03-10",
    description: "Rent Payment",
    status: "Cleared",
    otherAccounts: ["expenses:rent"],
    change: [{ commodity: "USD", quantity: "-1500.00" }],
    runningTotal: [{ commodity: "USD", quantity: "3539.57" }],
    tags: {},
  },
];

export const mockRules = [
  {
    id: "aabb1122",
    pattern: "AMAZON|amazon\\.com",
    payee: "Amazon",
    account: "expenses:shopping",
    tags: {},
    priority: 5,
  },
  {
    id: "ccdd3344",
    pattern: "STARBUCKS|starbucks",
    payee: "Starbucks",
    account: "expenses:dining",
    tags: { category: "coffee" },
    priority: 10,
  },
  {
    id: "eeff5566",
    pattern: "^(WHOLE FOODS|Whole Foods)",
    payee: "Whole Foods Market",
    account: "expenses:groceries",
    tags: {},
    priority: 15,
  },
  {
    id: "aabb7788",
    pattern: "NETFLIX",
    payee: "Netflix",
    account: "expenses:subscriptions",
    tags: { auto: "yes" },
    priority: 20,
  },
];

export const mockTemplates = [
  {
    id: "tmpl0001",
    name: "Mortgage Payment",
    payee: "Bank of America",
    note: "Mortgage",
    postings: [
      { account: "assets:checking", commodity: "USD", defaultQuantity: "", comment: "" },
      { account: "liabilities:mortgage:principal", commodity: "USD", defaultQuantity: "800.00", comment: "" },
      { account: "liabilities:mortgage:interest", commodity: "USD", defaultQuantity: "600.00", comment: "" },
      { account: "liabilities:mortgage:escrow", commodity: "USD", defaultQuantity: "100.00", comment: "" },
    ],
    tags: { category: "housing" },
  },
  {
    id: "tmpl0002",
    name: "Bi-weekly Paycheck",
    payee: "Employer Inc",
    note: "Salary",
    postings: [
      { account: "assets:checking", commodity: "USD", defaultQuantity: "3200.00", comment: "" },
      { account: "income:salary", commodity: "USD", defaultQuantity: "", comment: "" },
    ],
    tags: {},
  },
];

export const mockImportCandidates = [
  {
    transaction: {
      fid: "",
      date: "2026-03-28",
      description: "AMAZON.COM PURCHASE",
      postings: [
        {
          account: "assets:checking",
          amounts: [{ commodity: "USD", quantity: "-42.99" }],
        },
        {
          account: "expenses:unknown",
          amounts: [{ commodity: "USD", quantity: "42.99" }],
        },
      ],
      tags: {},
    },
    isDuplicate: false,
    matchedRuleId: "aabb1122",
  },
  {
    transaction: {
      fid: "",
      date: "2026-03-27",
      description: "STARBUCKS #4821",
      postings: [
        {
          account: "assets:checking",
          amounts: [{ commodity: "USD", quantity: "-6.75" }],
        },
        {
          account: "expenses:unknown",
          amounts: [{ commodity: "USD", quantity: "6.75" }],
        },
      ],
      tags: {},
    },
    isDuplicate: false,
    matchedRuleId: "ccdd3344",
  },
  {
    transaction: {
      fid: "",
      date: "2026-03-26",
      description: "Whole Foods Market",
      postings: [
        {
          account: "assets:checking",
          amounts: [{ commodity: "USD", quantity: "-87.43" }],
        },
        {
          account: "expenses:groceries",
          amounts: [{ commodity: "USD", quantity: "87.43" }],
        },
      ],
      tags: {},
    },
    isDuplicate: true,
    matchedRuleId: "eeff5566",
  },
  {
    transaction: {
      fid: "",
      date: "2026-03-25",
      description: "MONTHLY GAS BILL",
      postings: [
        {
          account: "assets:checking",
          amounts: [{ commodity: "USD", quantity: "-84.00" }],
        },
        {
          account: "expenses:unknown",
          amounts: [{ commodity: "USD", quantity: "84.00" }],
        },
      ],
      tags: {},
    },
    isDuplicate: false,
    matchedRuleId: "",
  },
];

export const mockAccountDeclarations = [
  { name: "assets:checking", hasPostings: true, kind: "cash", liquidity: "LIQUIDITY_LIQUID" },
  { name: "assets:savings", hasPostings: true },
  { name: "expenses:dining", hasPostings: true },
  { name: "expenses:groceries", hasPostings: true },
  { name: "expenses:household", hasPostings: false },
  { name: "expenses:rent", hasPostings: true },
  { name: "expenses:shopping", hasPostings: true },
  { name: "expenses:subscriptions", hasPostings: false },
  { name: "expenses:transport", hasPostings: true },
  { name: "expenses:utilities", hasPostings: false },
  {
    name: "expenses:housing:mortgage:principal",
    hasPostings: true,
  },
  {
    name: "expenses:housing:mortgage:interest",
    hasPostings: true,
  },
  { name: "expenses:housing:insurance", hasPostings: false },
  { name: "income:salary", hasPostings: true },
  {
    name: "liabilities:creditcard",
    hasPostings: true,
    kind: "credit-card",
    liquidity: "LIQUIDITY_LIQUID",
    creditLimit: { commodity: "USD", quantity: "15000" },
  },
  { name: "assets:oldbank", hasPostings: false, closed: true },
];

// The server's catalog (internal/accountkind).
export const mockAccountKinds = [
  ["cash", "Cash", "ASSETS", true],
  ["investments", "Investments", "ASSETS", true],
  ["retirement", "Retirement", "ASSETS", false],
  ["real-estate", "Real estate", "ASSETS", false],
  ["vehicle", "Vehicle", "ASSETS", false],
  ["other-asset", "Other asset", "ASSETS", false],
  ["credit-card", "Credit card", "LIABILITIES", true],
  ["mortgage", "Mortgage", "LIABILITIES", false],
  ["auto-loan", "Auto loan", "LIABILITIES", false],
  ["student-loan", "Student loan", "LIABILITIES", false],
  ["other-debt", "Other debt", "LIABILITIES", false],
].map(([slug, label, section, defaultLiquid]) => ({
  slug, label, section: `ACCOUNT_SECTION_${section}`, defaultLiquid,
}));

export const mockPortfolioHoldings = {
  holdings: [
    {
      account: "assets:investments:aapl",
      symbol: "AAPL",
      quantity: "40",
      latestPrice: { commodity: "USD", quantity: "178.50" },
      currentValue: { commodity: "USD", quantity: "7140.00" },
      portfolioPct: 64.2,
      priceDate: "2026-03-01",
      bookValue: { commodity: "USD", quantity: "4000.00" },
      unrealizedGain: { commodity: "USD", quantity: "3140.00" },
      unrealizedGainPct: 78.5,
    },
    {
      account: "assets:investments:msft",
      symbol: "MSFT",
      quantity: "10",
      latestPrice: { commodity: "USD", quantity: "398.00" },
      currentValue: { commodity: "USD", quantity: "3980.00" },
      portfolioPct: 35.8,
      priceDate: "2026-03-01",
      bookValue: { commodity: "USD", quantity: "3200.00" },
      unrealizedGain: { commodity: "USD", quantity: "780.00" },
      unrealizedGainPct: 24.38,
    },
    {
      account: "assets:investments:voo",
      symbol: "VOO",
      quantity: "2",
      latestPrice: null,
      currentValue: null,
      portfolioPct: 0,
      priceDate: "",
      bookValue: null,
      unrealizedGain: null,
      unrealizedGainPct: 0,
    },
  ],
  totalValue: { commodity: "USD", quantity: "11120.00" },
  currencyTotals: [{ commodity: "USD", quantity: "11120.00" }],
  asOfDate: "2026-03-01",
};

export const mockPortfolioTimeseries = {
  snapshots: [
    {
      date: "2025-03-01",
      totalValue: { commodity: "USD", quantity: "7510.00" },
      costBasis: { commodity: "USD", quantity: "6000.00" },
    },
    {
      date: "2025-04-01",
      totalValue: { commodity: "USD", quantity: "7820.00" },
      costBasis: { commodity: "USD", quantity: "6000.00" },
    },
    {
      date: "2025-05-01",
      totalValue: { commodity: "USD", quantity: "8130.00" },
      costBasis: { commodity: "USD", quantity: "6000.00" },
    },
    {
      date: "2025-06-01",
      totalValue: { commodity: "USD", quantity: "7940.00" },
      costBasis: { commodity: "USD", quantity: "6000.00" },
    },
    {
      date: "2025-07-01",
      totalValue: { commodity: "USD", quantity: "8450.00" },
      costBasis: { commodity: "USD", quantity: "6500.00" },
    },
    {
      date: "2025-08-01",
      totalValue: { commodity: "USD", quantity: "8820.00" },
      costBasis: { commodity: "USD", quantity: "6500.00" },
    },
    {
      date: "2025-09-01",
      totalValue: { commodity: "USD", quantity: "8640.00" },
      costBasis: { commodity: "USD", quantity: "6500.00" },
    },
    {
      date: "2025-10-01",
      totalValue: { commodity: "USD", quantity: "9180.00" },
      costBasis: { commodity: "USD", quantity: "6500.00" },
    },
    {
      date: "2025-11-01",
      totalValue: { commodity: "USD", quantity: "9560.00" },
      costBasis: { commodity: "USD", quantity: "6500.00" },
    },
    {
      date: "2025-12-01",
      totalValue: { commodity: "USD", quantity: "9820.00" },
      costBasis: { commodity: "USD", quantity: "6500.00" },
    },
    {
      date: "2026-01-01",
      totalValue: { commodity: "USD", quantity: "10240.00" },
      costBasis: { commodity: "USD", quantity: "7000.00" },
    },
    {
      date: "2026-02-01",
      totalValue: { commodity: "USD", quantity: "9980.00" },
      costBasis: { commodity: "USD", quantity: "7000.00" },
    },
    {
      date: "2026-03-01",
      totalValue: { commodity: "USD", quantity: "10650.00" },
      costBasis: { commodity: "USD", quantity: "7000.00" },
    },
    {
      date: "2026-04-01",
      totalValue: { commodity: "USD", quantity: "10390.00" },
      costBasis: { commodity: "USD", quantity: "6900.00" },
    },
    {
      date: "2026-05-01",
      totalValue: { commodity: "USD", quantity: "11120.00" },
      costBasis: { commodity: "USD", quantity: "7200.00" },
    },
  ],
};

export const mockImports = [
  {
    importBatchId: "2026-03-28-a1b2c3d4",
    date: "2026-03-28",
    source: "csv",
    transactionCount: 3,
  },
  {
    importBatchId: "2026-03-15-b2c3d4e5",
    date: "2026-03-15",
    source: "stripe",
    transactionCount: 5,
  },
  {
    importBatchId: "2026-02-28-c3d4e5f6",
    date: "2026-02-28",
    source: "csv",
    transactionCount: 3,
    // Its original file is a document (MOCK_IMPORT_CSV_ID); the other CSV
    // batches predate documents and are read with GetImportFile.
    documentId: MOCK_IMPORT_CSV_ID,
  },
  {
    importBatchId: "2026-01-31-d4e5f6a7",
    date: "2026-01-31",
    source: "csv",
    transactionCount: 12,
  },
];

export const mockSnapshots = [
  {
    hash: "9f3a1c4b8e2d7a6f5b4c3d2e1a0b9c8d7e6f5a40",
    message: "float: edit transaction (a1b2c3d4)",
    timestamp: "2026-04-29T10:14:08-04:00",
  },
  {
    hash: "7c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c01",
    message: "float: add transaction (e5f6a7b8)",
    timestamp: "2026-04-28T16:42:31-04:00",
  },
  {
    hash: "4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a30",
    message: "float: import 2026-04-15-b2c3d4e5",
    timestamp: "2026-04-15T09:03:55-04:00",
  },
  {
    hash: "1f2e3d4c5b6a7980abcdef0123456789abcdef01",
    message: "float: init",
    timestamp: "2026-01-02T12:00:00-04:00",
  },
];

export const mockSnapshotDiffs = {
  "9f3a1c4b8e2d7a6f5b4c3d2e1a0b9c8d7e6f5a40": {
    hash: "9f3a1c4b8e2d7a6f5b4c3d2e1a0b9c8d7e6f5a40",
    files: [
      {
        path: "2026/04.journal",
        oldPath: "",
        changeType: "modified",
        isBinary: false,
        patch: `diff --git a/2026/04.journal b/2026/04.journal
index 4a58007052a65fbc..ad116abbb07be5c0 100644
--- a/2026/04.journal
+++ b/2026/04.journal
@@ -12,9 +12,9 @@
 2026-04-22 (e5f6a7b8) BLUE BOTTLE COFFEE
     expenses:food:coffee     5.75 USD
     assets:checking         -5.75 USD

-2026-04-25 (a1b2c3d4) AMAZON.COM PURCHASE
-    expenses:shopping       42.99 USD
-    assets:checking        -42.99 USD
+2026-04-25 (a1b2c3d4) AMAZON.COM PURCHASE | books
+    expenses:books          42.99 USD
+    assets:checking        -42.99 USD

 2026-04-27 (c3d4e5f6) WHOLE FOODS MARKET
     expenses:food:groceries  87.50 USD
`,
      },
    ],
  },
  "4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a30": {
    hash: "4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f2a30",
    files: [
      {
        path: "2026/04.journal",
        oldPath: "",
        changeType: "added",
        isBinary: false,
        patch: `diff --git a/2026/04.journal b/2026/04.journal
new file mode 100644
index 0000000000000000..4a58007052a65fbc
--- /dev/null
+++ b/2026/04.journal
@@ -0,0 +1,5 @@
+2026-04-15 (b2c3d4e5) ACME CORP DIRECT DEPOSIT
+    income:salary       -2500.00 USD
+    assets:checking      2500.00 USD
+
+; imported from 2026-04-15-b2c3d4e5
`,
      },
      {
        path: "rules.json",
        oldPath: "",
        changeType: "modified",
        isBinary: false,
        patch: `diff --git a/rules.json b/rules.json
index abc123..def456 100644
--- a/rules.json
+++ b/rules.json
@@ -3,6 +3,11 @@
       "pattern": "AMAZON",
       "account": "expenses:shopping",
       "priority": 10
+    },
+    {
+      "pattern": "ACME CORP",
+      "account": "income:salary",
+      "priority": 5
     }
   ]
 }
`,
      },
    ],
  },
};

export const mockImportedTransactions = [
  {
    fid: "a1b2c3d4",
    date: "2026-03-28",
    description: "AMAZON.COM PURCHASE",
    postings: [
      {
        account: "expenses:shopping",
        amounts: [{ commodity: "USD", quantity: "42.99" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-42.99" }],
      },
    ],
    tags: {},
    status: "Pending",
  },
  {
    fid: "a1b2c3d5",
    date: "2026-03-28",
    description: "STARBUCKS #4821",
    postings: [
      {
        account: "expenses:dining",
        amounts: [{ commodity: "USD", quantity: "6.75" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-6.75" }],
      },
    ],
    tags: {},
    status: "Pending",
  },
  {
    fid: "a1b2c3d6",
    date: "2026-03-27",
    description: "MONTHLY GAS BILL",
    postings: [
      {
        account: "expenses:utilities",
        amounts: [{ commodity: "USD", quantity: "84.00" }],
      },
      {
        account: "assets:checking",
        amounts: [{ commodity: "USD", quantity: "-84.00" }],
      },
    ],
    tags: {},
    status: "Pending",
  },
];

export const mockApplyPreviews = [
  {
    fid: "a1b2c3d5",
    description: "AMAZON.COM purchase",
    matchedRuleId: "aabb1122",
    currentAccount: "expenses:shopping",
    newAccount: "",
    currentPayee: "Amazon",
    newPayee: "",
    addTags: {},
  },
  {
    fid: "c3d4e5f7",
    description: "Starbucks morning coffee",
    matchedRuleId: "ccdd3344",
    currentAccount: "expenses:dining",
    newAccount: "",
    currentPayee: "",
    newPayee: "Starbucks",
    addTags: { category: "coffee" },
  },
  {
    fid: "e5f6g7h8",
    description: "Whole Foods Market produce run",
    matchedRuleId: "eeff5566",
    currentAccount: "expenses:unknown",
    newAccount: "expenses:groceries",
    currentPayee: "",
    newPayee: "Whole Foods Market",
    addTags: {},
  },
];

export const mockStripeLinkedAccounts = [
  {
    stripeAccountId: "fca_chase_abc123",
    hledgerAccount: "assets:checking:chase",
    displayName: "Chase Checking ****1234",
    institutionName: "Chase",
    lastFetchedAt: "2026-05-10T00:00:00Z",
  },
  {
    stripeAccountId: "fca_bofa_xyz789",
    hledgerAccount: "assets:savings:bofa",
    displayName: "Bank of America Savings ****5678",
    institutionName: "Bank of America",
    lastFetchedAt: "2026-05-09T00:00:00Z",
    importFrom: "2026-04-01",
  },
];

export const mockStripeImportCandidates = [
  {
    transaction: {
      fid: "",
      date: "2026-05-10",
      description: "STARBUCKS #1234",
      postings: [
        {
          account: "assets:checking:chase",
          amounts: [{ commodity: "USD", quantity: "-6.75" }],
        },
        {
          account: "expenses:unknown",
          amounts: [{ commodity: "USD", quantity: "6.75" }],
        },
      ],
      tags: {},
    },
    matchedRuleId: "ccdd3344",
    sourceId: "fctxn_starbucks_1234",
  },
  {
    transaction: {
      fid: "",
      date: "2026-05-08",
      description: "ELECTRIC BILL",
      postings: [
        {
          account: "assets:checking:chase",
          amounts: [{ commodity: "USD", quantity: "-95.00" }],
        },
        {
          account: "expenses:unknown",
          amounts: [{ commodity: "USD", quantity: "95.00" }],
        },
      ],
      tags: {},
    },
    matchedRuleId: "",
    sourceId: "fctxn_electric_0508",
  },
];

function makeAmountList(quantity) {
  return { amounts: [{ commodity: "USD", quantity: String(quantity) }] };
}

const MOCK_IS_PERIODS = [
  "2025-04-01",
  "2025-05-01",
  "2025-06-01",
  "2025-07-01",
  "2025-08-01",
  "2025-09-01",
  "2025-10-01",
  "2025-11-01",
  "2025-12-01",
  "2026-01-01",
  "2026-02-01",
  "2026-03-01",
];

// Monthly figures vary so the Reports matrix's per-row heat shading shows;
// parent, total and net rows are derived so the report stays consistent.
const MOCK_IS_REVENUE = {
  salary: [5200, 5200, 5200, 5200, 5200, 5200, 5200, 5200, 5200, 5200, 5200, 5200],
  freelance: [0, 800, 0, 0, 1200, 0, 0, 450, 0, 0, 900, 0],
};
const MOCK_IS_EXPENSES = {
  groceries: [412.18, 468.4, 431.05, 502.77, 445.3, 450, 438.62, 471.9, 455.25, 520.14, 433.8, 450],
  dining: [180.5, 240.25, 196, 265.8, 210, 210, 188.4, 232.6, 301.45, 175, 205.3, 210],
  utilities: [140.2, 118.6, 98.45, 92.1, 121.75, 128.3, 145.9, 168.2, 182.4, 175.35, 151.1, 95],
  rent: [1500, 1500, 1500, 1500, 1500, 1500, 1500, 1500, 1500, 1500, 1500, 1500],
  subscriptions: [57.43, 57.43, 57.43, 57.43, 57.43, 57.43, 57.43, 57.43, 69.42, 69.42, 69.42, 69.42],
  transport: [42, 61.5, 28, 55.25, 49, 57.8, 31.4, 64.9, 38, 45.6, 52.3, 28],
};

const sumSeries = (series) =>
  MOCK_IS_PERIODS.map((_, i) => series.reduce((sum, s) => sum + s[i], 0));
const toAmountLists = (values) => values.map((v) => makeAmountList(v.toFixed(2)));
const seriesTotal = (values) => [
  { commodity: "USD", quantity: values.reduce((a, b) => a + b, 0).toFixed(2) },
];

function mockISRows(section, prefix, accounts, { parent } = {}) {
  const totals = sumSeries(Object.values(accounts));
  const rows = [];
  if (parent) {
    rows.push({
      displayName: prefix,
      fullName: prefix,
      indent: 0,
      section,
      isTotal: false,
      perPeriodAmounts: toAmountLists(totals),
      totalAmounts: seriesTotal(totals),
    });
  }
  for (const [name, values] of Object.entries(accounts)) {
    if (values.every((v) => v === 0)) continue;
    rows.push({
      displayName: name,
      fullName: `${prefix}:${name}`,
      indent: 1,
      section,
      isTotal: false,
      perPeriodAmounts: values.map((v) => (v === 0 ? { amounts: [] } : makeAmountList(v.toFixed(2)))),
      totalAmounts: seriesTotal(values),
    });
  }
  rows.push({
    displayName: `Total ${section}`,
    fullName: "",
    indent: 0,
    section,
    isTotal: true,
    perPeriodAmounts: toAmountLists(totals),
    totalAmounts: [],
  });
  return { rows, totals };
}

const MOCK_IS_REV = mockISRows("Revenues", "income", MOCK_IS_REVENUE);
const MOCK_IS_EXP = mockISRows("Expenses", "expenses", MOCK_IS_EXPENSES, { parent: true });

export const mockIncomeStatementTimeseries = {
  periods: MOCK_IS_PERIODS,
  rows: [...MOCK_IS_REV.rows, ...MOCK_IS_EXP.rows],
  netAmounts: toAmountLists(MOCK_IS_REV.totals.map((v, i) => v - MOCK_IS_EXP.totals[i])),
};

function mockStripeRefreshMessages(stripeAccountId) {
  return [
    {
      progress: {
        stripeAccountId,
        status: "starting",
        attempt: 0,
        elapsedSeconds: "0",
        refreshId: "",
        message: "starting refresh",
      },
    },
    {
      result: {
        stripeAccountId,
        refreshId: "trr_mock123",
        succeeded: true,
        errorMessage: "",
      },
    },
  ];
}

// Mutations floatd marks as undoable: their mocked responses carry a fake
// snapshot in the float-snapshot trailer, as the real UndoInterceptor does
// (see handler_undo.go), so the app shows its undo toast.
export const UNDOABLE_METHODS = new Set([
  "DeleteTransaction",
  "UpdateTransaction",
  "BulkEditTransactions",
  "BulkDeleteTransactions",
  "ApplyRules",
  "ImportTransactions",
  "ImportStructuredTransactions",
  "DeleteRule",
  "DeleteTemplate",
  "DeletePrice",
  "DeleteAccountDeclaration",
  "SetAccountClosed",
  "UpdateAccountMetadata",
  "RestoreSnapshot",
  "UploadDocument",
  "UpdateDocument",
  "DeleteDocument",
]);

// mockSnapshotHash returns the nth fake 40-hex snapshot hash.
export function mockSnapshotHash(n) {
  return n.toString(16).padStart(40, "a");
}
const snapshotCounters = new WeakMap();
function nextSnapshot(page) {
  const n = (snapshotCounters.get(page) ?? 0) + 1;
  snapshotCounters.set(page, n);
  return mockSnapshotHash(n);
}

function encodeConnectStreamingBody(messages, trailers = {}) {
  const parts = [];
  for (const msg of messages) {
    const json = JSON.stringify(msg);
    const buf = Buffer.from(json, "utf8");
    const header = Buffer.alloc(5);
    header[0] = 0x00;
    header.writeUInt32BE(buf.length, 1);
    parts.push(header, buf);
  }
  const metadata = Object.fromEntries(Object.entries(trailers).map(([k, v]) => [k, [v]]));
  const trailer = Buffer.from(JSON.stringify(Object.keys(metadata).length ? { metadata } : {}), "utf8");
  const eosHeader = Buffer.alloc(5);
  eosHeader[0] = 0x02;
  eosHeader.writeUInt32BE(trailer.length, 1);
  parts.push(eosHeader, trailer);
  return Buffer.concat(parts);
}

// LedgerService methods each page called that fell through to the default
// case below. tests/fixtures.js fails the test if this is non-empty.
export const unmockedCalls = new WeakMap();

// Problems with streamed mock messages, per page: a message that doesn't
// decode as the method's response type, or a streaming method answered with
// a unary JSON body. tests/fixtures.js fails the test if this is non-empty.
// (Unary bodies are checked in the fixture from the response itself; a
// streamed body can't be, because some Chromium builds hand it back to
// Playwright re-encoded as text.)
export const mockSchemaErrors = new WeakMap();

function recordSchemaError(page, message) {
  if (!mockSchemaErrors.has(page)) mockSchemaErrors.set(page, []);
  mockSchemaErrors.get(page).push(message);
}

// fulfillStream answers a server-streaming RPC with Connect JSON envelopes,
// after checking each message against the method's response schema. A oneof
// is written as its field ({ result: {...} }), not as { case, value }.
async function fulfillStream(route, page, method, messages) {
  const output = rpcMethods.get(method).output;
  for (const m of messages) {
    try {
      fromJson(output, m);
    } catch (err) {
      recordSchemaError(page, `mock ${method} stream message doesn't match ${output.typeName}: ${err.message}`);
    }
  }
  const trailers = UNDOABLE_METHODS.has(method) ? { "float-snapshot": nextSnapshot(page) } : {};
  await route.fulfill({
    status: 200,
    contentType: "application/connect+json",
    body: encodeConnectStreamingBody(messages, trailers),
  });
}

const isBankPosting = (p) => /^(assets?|liabilit(y|ies))(:|$)/i.test(p.account);

// defaultSuggestions is a plausible CategorySuggestions for a mocked
// transaction (see mockLedgerApi's `suggestions`).
function defaultSuggestions(tx) {
  const category = tx?.postings.length === 2 && tx.postings.find((p) => !isBankPosting(p));
  if (!category) return { unavailable: "the transaction has no single category to set (a split or an account transfer)" };
  if (category.account.includes("unknown")) {
    return {
      confident: true,
      candidates: [
        { account: "expenses:dining", source: "SUGGESTION_SOURCE_MODEL", probability: 0.93 },
        { account: "expenses:groceries", source: "SUGGESTION_SOURCE_MODEL", probability: 0.05 },
      ],
    };
  }
  return {
    confident: true,
    candidates: [
      { account: category.account, source: "SUGGESTION_SOURCE_HISTORY", historyCount: 8 },
      { account: "expenses:utilities", source: "SUGGESTION_SOURCE_HISTORY", historyCount: 1 },
    ],
  };
}

// applyReviewOperation applies one bulk edit operation of the review page.
function applyReviewOperation(tx, op) {
  if (op.markReviewed) return { ...tx, status: op.markReviewed.reviewed ? "Cleared" : "" };
  if (op.setCategoryAccount) {
    const category = tx.postings.find((p) => !isBankPosting(p));
    const { account } = op.setCategoryAccount;
    return { ...tx, postings: tx.postings.map((p) => (p === category ? { ...p, account } : p)) };
  }
  return tx;
}

// updatedTransaction applies an UpdateTransaction request. Unlike hledger it
// doesn't infer a missing amount.
function updatedTransaction(tx, req) {
  const [payee, note] = (req.description ?? "").split("|").map((s) => s.trim());
  return {
    ...tx,
    description: req.description,
    ...(note === undefined ? { payee: undefined, note: undefined } : { payee, note }),
    date: req.date || tx.date,
    postings: req.postings.map(({ commodity, quantity, cost, costBasis, ...p }) => ({
      ...p,
      amounts: quantity ? [{ commodity, quantity, cost, costBasis }] : [],
    })),
    tags: req.replaceTags || Object.keys(req.tags ?? {}).length > 0 ? req.tags ?? {} : tx.tags,
    status: req.status || tx.status,
  };
}

export async function mockLedgerApi(
  page,
  {
    transactions: transactionsOverride,
    accountRegisterRows,
    accountDeclarations,
    portfolioHoldings,
    prices,
    priceUpdateSchedules = [],
    priceApiKeyConfigured = true,
    balanceTreeRows,
    stripeEnabled = true,
    aiEnabled = true,
    decisionModel = "", // SetAIDecisionModel changes it
    unmatchedTransfers = [],
    accounts = mockAccounts,
    // Another household for the net worth reports, from mock-net-worth.js.
    netWorth,
    creditUtilization,
    // SuggestCategories answers: { [fid]: CategorySuggestions }, or null for
    // none at all (no history and no decision model). By default a real
    // category counts as seen before and an unknown one as a model's guess.
    suggestions,
    // Apply transaction edits (BulkEditTransactions' setCategoryAccount and
    // markReviewed, UpdateTransaction, DeleteTransaction) to what
    // ListTransactions returns. Off by default: edits are accepted and ignored.
    applyEdits = false,
  } = {},
) {
  const netWorthReports = netWorth && mockNetWorthReports(netWorth);
  // Documents live in per-page state, so uploads, edits and deletes show up
  // in later calls.
  const documentStore = createDocumentStore([
    ...(transactionsOverride ?? mockTransactions),
    ...(accountRegisterRows ?? mockAccountRegisterRows),
  ]);
  // Transactions and register rows report their documentIds from the store,
  // so attaching, detaching and uploading with attachFids show up on rows.
  const withDocumentIds = (tx) => {
    const documentIds = tx.fid ? documentStore.documentIdsFor(tx.fid) : [];
    return documentIds.length > 0 || tx.documentIds ? { ...tx, documentIds } : tx;
  };

  let transactions = transactionsOverride ?? mockTransactions;
  const editTransactions = (fids, edit) => {
    if (applyEdits) transactions = transactions.map((tx) => (fids.includes(tx.fid) ? edit(tx) : tx));
  };

  const reviewed = new Map(); // review session → fids in its snapshot

  await page.route("**/float.v1.LedgerService/**", async (route) => {
    const url = route.request().url();
    const method = url.split("/").pop();

    let body = {};
    // The document-store state a write started from, filed under the
    // response's snapshot hash so UndoSnapshot can restore it.
    let documentsBefore = null;

    let reqBody = {};
    try {
      reqBody = JSON.parse(route.request().postData() || "{}");
    } catch (_) {}

    let documentResult;
    try {
      documentResult = documentStore.handle(method, reqBody);
    } catch (err) {
      if (!err.rpcError) throw err;
      const { status, code, message } = err.rpcError;
      await route.fulfill({ status, contentType: "application/json", body: JSON.stringify({ code, message }) });
      return;
    }
    if (documentResult) {
      // Like floatd, a call that saved nothing (an upload of a file already
      // stored) gets no snapshot trailer.
      const headers = {};
      if (documentResult.undoable) {
        headers["trailer-float-snapshot"] = nextSnapshot(page);
        documentStore.remember(headers["trailer-float-snapshot"], documentResult.before);
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        headers,
        body: JSON.stringify(documentResult.body),
      });
      return;
    }

    switch (method) {
      case "ListAccounts":
        body = { accounts };
        break;
      case "ListTags":
        body = { tags: ["category", "memo", "reimbursable"] };
        break;
      case "FindUnmatchedTransfers":
        body = { transfers: unmatchedTransfers, account: "equity:transfers", windowDays: 5 };
        break;
      case "GetBalanceAssertionStatus":
        body = {
          accounts: [
            {
              account: "liabilities:creditcard",
              type: "L",
              balance: [{ commodity: "USD", quantity: "-842.18" }],
              transactionsSinceLastAssertion: 6,
              lastTransaction: mockTransactions[0],
            },
            {
              account: "assets:checking",
              type: "A",
              balance: [{ commodity: "USD", quantity: "3214.55" }],
              lastAssertionDate: "2026-03-20",
              transactionsSinceLastAssertion: 3,
              lastTransaction: mockTransactions[0],
            },
            {
              account: "assets:investments:brokerage",
              type: "A",
              balance: [
                {
                  commodity: "AAPL",
                  quantity: "10",
                  cost: {
                    quantity: "150.00",
                    commodity: "USD",
                    isTotal: false,
                  },
                },
                {
                  commodity: "AAPL",
                  quantity: "5",
                  cost: {
                    quantity: "170.00",
                    commodity: "USD",
                    isTotal: false,
                  },
                },
                {
                  commodity: "GOOGL",
                  quantity: "3",
                  cost: {
                    quantity: "175.00",
                    commodity: "USD",
                    isTotal: false,
                  },
                },
                { commodity: "USD", quantity: "1842.30" },
              ],
              lastAssertionDate: "2025-08-15",
              transactionsSinceLastAssertion: 1,
              lastTransaction: mockTransactions[0],
            },
            {
              account: "assets:savings",
              type: "A",
              balance: [{ commodity: "USD", quantity: "12500.00" }],
              lastAssertionDate: "2025-11-01",
              transactionsSinceLastAssertion: 0,
              lastTransaction: mockTransactions[0],
            },
          ],
        };
        break;
      case "GetBalances": {
        const query = reqBody.query || [];
        const isExpense = query.includes("type:X");
        const isRevenue = query.includes("type:R");
        let rows;
        if (reqBody.tree) {
          // The Accounts page asks for every account type as one tree.
          rows = query.includes("type:AL") ? mockAccountTreeRows : (balanceTreeRows ?? mockFullAccountTreeRows);
        }
        else if (isExpense) rows = mockExpenseBalanceRows;
        else if (isRevenue) rows = mockRevenueBalanceRows;
        else if (reqBody.depth === 1 && query.includes("type:AL"))
          // The net-worth summary (lib/net-worth.js): its total is net worth.
          rows = netWorthReports?.summaryRows ?? mockBalanceRows.filter((r) => r.fullName === "assets" || r.fullName === "liabilities");
        else
          rows = reqBody.depth === 1 ? mockBalanceRows : mockAccountBalanceRows;
        // hledger's report total; only the flat reports (expense/revenue
        // leaves, depth-1 assets/liabilities) whose rows don't overlap are
        // summed here.
        const total = rows === netWorthReports?.summaryRows ? netWorthReports.summaryTotal :
          isExpense || isRevenue || (!reqBody.tree && reqBody.depth === 1 && query.includes("type:AL"))
            ? [{
                commodity: "USD",
                quantity: rows
                  .reduce((sum, r) => sum + parseFloat(r.amounts?.[0]?.quantity || 0), 0)
                  .toFixed(2),
              }]
            : [];
        body = { report: { rows, total } };
        break;
      }
      case "ListPayees": {
        const allPayees = [
          ...new Set(
            mockTransactions.filter((tx) => tx.payee).map((tx) => tx.payee),
          ),
        ].sort();
        body = { payees: allPayees };
        break;
      }
      case "ListTransactions": {
        let txs = transactions;
        const query = reqBody.query || [];
        for (const token of query) {
          if (token === "not:desc:.*[|].*") {
            txs = txs.filter((tx) => !tx.payee);
          } else if (token.startsWith("payee:")) {
            // hledger treats the value as a case-insensitive regex.
            const payeeRe = new RegExp(token.slice("payee:".length), "i");
            txs = txs.filter((tx) => tx.payee && payeeRe.test(tx.payee));
          } else if (token.startsWith("tag:float-docs=")) {
            const linked = documentStore.linkedFor(token.slice("tag:float-docs=".length));
            txs = txs.filter((tx) => linked.has(tx.fid));
          } else if (token.startsWith("code:")) {
            const fidFilter = token.slice("code:".length).toLowerCase();
            txs = txs.filter(
              (tx) => tx.fid && tx.fid.toLowerCase().startsWith(fidFilter),
            );
          }
          if (token.startsWith("acct:")) {
            const acctFilter = token.slice("acct:".length).toLowerCase();
            txs = txs.filter(
              (tx) =>
                tx.postings &&
                tx.postings.some((p) =>
                  p.account.toLowerCase().includes(acctFilter),
                ),
            );
          }
          // hledger status: tokens ("status:*" Cleared, "status:!" Pending,
          // "status:" Unmarked), optionally negated with "not:".
          const statusMatch = token.match(/^(not:)?status:([*!]?)$/);
          if (statusMatch) {
            const want = { "*": "Cleared", "!": "Pending", "": "" }[statusMatch[2]];
            const negate = !!statusMatch[1];
            txs = txs.filter((tx) => ((tx.status || "") === want) !== negate);
          }
        }
        // Like the server: total counts every match, then limit/offset page.
        const total = txs.length;
        const offset = reqBody.offset || 0;
        const limit = reqBody.limit || 0;
        txs = txs.slice(offset, limit > 0 ? offset + limit : undefined);
        body = { transactions: txs.map(withDocumentIds), total, hasNext: limit > 0 && offset + limit < total };
        break;
      }
      case "ListLots":
        body = { lots: mockLots };
        break;
      case "GetAccountRegister":
        body = {
          rows: (accountRegisterRows ?? mockAccountRegisterRows).map(withDocumentIds),
          total: (accountRegisterRows ?? mockAccountRegisterRows).length,
          hasNext: false,
        };
        break;
      case "GetNetWorthTimeseries":
        body = { snapshots: netWorthReports?.snapshots ?? mockNetWorthSnapshots };
        break;
      case "GetNetWorthBreakdown":
        try {
          body = mockNetWorthBreakdown(reqBody, netWorth ?? mockNetWorth);
        } catch (err) {
          await route.fulfill({
            status: 400,
            contentType: "application/json",
            body: JSON.stringify({ code: "invalid_argument", message: err.message }),
          });
          return;
        }
        break;
      case "GetCreditUtilization":
        body = creditUtilization ?? netWorthReports?.creditUtilization ?? mockCreditUtilization;
        break;
      case "GetIncomeStatementTimeseries":
        body = mockIncomeStatementTimeseries;
        break;
      case "UpdateTransactionStatus":
        body = {};
        break;
      case "UpdateTransaction":
        editTransactions([reqBody.fid], (tx) => updatedTransaction(tx, reqBody));
        body = {};
        break;
      case "DeleteTransaction":
        if (applyEdits) transactions = transactions.filter((tx) => tx.fid !== reqBody.fid);
        body = {};
        break;
      case "ModifyTags":
        body = {};
        break;
      case "BulkEditTransactions": {
        // Document links are applied (so rows and documents reflect them),
        // and review edits with applyEdits; other operations are accepted
        // without changing the mock data.
        try {
          documentsBefore = documentStore.bulkEdit(reqBody);
        } catch (err) {
          if (!err.rpcError) throw err;
          const { status, code, message } = err.rpcError;
          await route.fulfill({ status, contentType: "application/json", body: JSON.stringify({ code, message }) });
          return;
        }
        const fids = new Set(reqBody.fids ?? []);
        editTransactions([...fids], (tx) => (reqBody.operations ?? []).reduce(applyReviewOperation, tx));
        body = { transactions: transactions.filter((tx) => fids.has(tx.fid)).map(withDocumentIds) };
        break;
      }
      case "ListBankProfiles":
        body = { profiles: mockBankProfiles };
        break;
      case "CreateBankProfile":
        body = {
          profile: { name: reqBody.name, rulesFile: reqBody.rulesFile },
        };
        break;
      case "GetBankProfileContent":
        body = {
          rulesFile:
            mockBankProfiles.find((p) => p.name === reqBody.name)?.rulesFile ??
            "rules/chase.rules",
          rulesContent: btoa(
            "# hledger CSV import rules\nskip 1\nfields date, description, amount\naccount1 assets:checking\n",
          ),
        };
        break;
      case "UpdateBankProfile":
        body = {
          profile: {
            name: reqBody.newName || reqBody.name,
            rulesFile: "rules/chase.rules",
          },
        };
        break;
      case "DeleteBankProfile":
        body = {};
        break;
      case "PreviewImport":
        body = { candidates: mockImportCandidates };
        break;
      case "ImportTransactions":
        await fulfillStream(route, page, method, [{ result: { importedCount: 3, transactions: [] } }]);
        return;
      case "ListImports":
        body = { imports: mockImports };
        break;
      case "GetImportedTransactions":
        body = {
          transactions: mockImportedTransactions,
          total: mockImportedTransactions.length,
          hasNext: false,
        };
        break;
      case "GetImportFile": {
        // A batch whose file is a document is read from it (as floatd does);
        // the others stand in for files in the legacy uploads/ directory.
        const documentId = mockImports.find((imp) => imp.importBatchId === reqBody.importBatchId)?.documentId;
        let doc = null;
        try {
          if (documentId) doc = documentStore.handle("GetDocumentContent", { id: documentId }).body;
        } catch (_) {
          // Deleted: fall back to the legacy file below.
        }
        if (doc) {
          body = { csvContent: doc.content, filename: doc.filename, documentId };
          break;
        }
        body = {
          csvContent: btoa(
            "Date,Description,Amount\n2026-03-28,AMAZON.COM PURCHASE,-42.99\n2026-03-28,STARBUCKS #4821,-6.75\n2026-03-27,MONTHLY GAS BILL,-84.00\n",
          ),
          filename: (reqBody.importBatchId || "2026-03-28-a1b2c3d4") + ".csv",
        };
        break;
      }
      case "ListRules":
        body = { rules: mockRules };
        break;
      case "ListTemplates":
        body = { templates: mockTemplates };
        break;
      case "AddTemplate":
      case "UpdateTemplate":
        body = { id: "tmpl0003", name: reqBody.name, payee: reqBody.payee || "", note: reqBody.note || "", postings: reqBody.postings || [], tags: {} };
        break;
      case "DeleteTemplate":
        body = {};
        break;
      case "AddRule":
        body = {
          rule: {
            id: "new00001",
            pattern: reqBody.pattern,
            payee: reqBody.payee,
            account: reqBody.account,
            tags: reqBody.tags || {},
            priority: reqBody.priority || 0,
          },
        };
        break;
      case "UpdateRule":
        body = {
          rule: {
            id: reqBody.id,
            pattern: reqBody.pattern,
            payee: reqBody.payee,
            account: reqBody.account,
            tags: reqBody.tags || {},
            priority: reqBody.priority || 0,
          },
        };
        break;
      case "DeleteRule":
        body = {};
        break;
      case "PreviewApplyRules":
        body = { previews: mockApplyPreviews };
        break;
      case "ApplyRules":
        await fulfillStream(route, page, method, [
          { progress: { applied: 3, total: 3 } },
          { result: { appliedCount: 3 } },
        ]);
        return;
      case "AskQuestion":
        body = {
          hledgerArgs: "balance expenses:groceries date:lastmonth",
          answer:
            "You spent $450.00 on groceries last month. This includes $287.34 at Whole Foods Market and $162.66 at other grocery stores.",
          rawOutput:
            "               $450.00  expenses:groceries\n--------------------\n               $450.00",
          querySuccess: true,
        };
        break;
      case "SuggestRules":
        body = {
          suggestions: [
            {
              pattern: "AMAZON|amazon\\.com",
              payee: "Amazon",
              account: "expenses:shopping",
              tags: {},
              reasoning:
                "Multiple transactions with 'AMAZON' in the description, all categorized inconsistently. A single rule would normalize these.",
              exampleFids: ["a1b2c3d4", "e5f6g7h8", "i9j0k1l2"],
            },
            {
              pattern: "STARBUCKS|SBUX",
              payee: "Starbucks",
              account: "expenses:food:coffee",
              tags: {},
              reasoning:
                "Recurring Starbucks purchases appearing as unreviewed. Clear merchant pattern with consistent spend category.",
              exampleFids: ["m3n4o5p6", "q7r8s9t0"],
            },
            {
              pattern: "WHOLEFDS|WHOLE FOODS",
              payee: "Whole Foods",
              account: "expenses:food:groceries",
              tags: {},
              reasoning:
                "Whole Foods purchases appear regularly. Pattern covers both POS description variants.",
              exampleFids: ["u1v2w3x4"],
            },
          ],
        };
        break;
      case "SuggestCategories":
        body = {
          suggestions: (reqBody.fids ?? []).map((fid) => ({
            fid,
            ...(suggestions === undefined
              ? defaultSuggestions(transactions.find((tx) => tx.fid === fid))
              : suggestions?.[fid] ?? { unavailable: "no reviewed transactions from this merchant" }),
          })),
        };
        break;
      case "FindRuleIssues":
        body = {
          issues: [
            {
              issueType: "duplicate",
              ruleIds: ["aabb1122", "eeff5566"],
              explanation:
                "Both rules match overlapping merchant descriptions and set the same category, making one redundant.",
            },
            {
              issueType: "contradiction",
              ruleIds: ["ccdd3344", "aabb7788"],
              explanation:
                "These patterns can match the same transactions but set different payees, so the result depends on priority order.",
            },
          ],
        };
        break;
      case "ListAccountDeclarations":
        body = { declarations: accountDeclarations ?? mockAccountDeclarations };
        break;
      case "DeclareAccount":
        body = { declaration: { name: reqBody.name } };
        break;
      case "DeleteAccountDeclaration":
        body = {};
        break;
      case "SetAccountClosed":
      case "UpdateAccountMetadata":
        body = {};
        break;
      case "ListAccountKinds":
        body = { kinds: mockAccountKinds };
        break;
      case "ListPrices":
        body = { prices: prices ?? mockPrices };
        break;
      case "AddPrice":
        body = {
          price: {
            pid: "new00001",
            date: reqBody.date || "2026-03-28",
            commodity: reqBody.commodity,
            price: { commodity: reqBody.currency, quantity: reqBody.quantity },
          },
        };
        break;
      case "ListPriceUpdateSchedules":
        body = { schedules: priceUpdateSchedules, apiKeyConfigured: priceApiKeyConfigured };
        break;
      case "SetPriceUpdateSchedule":
        priceUpdateSchedules = priceUpdateSchedules.filter((s) => s.commodity !== reqBody.commodity);
        if (reqBody.interval) priceUpdateSchedules.push(reqBody);
        body = {};
        break;
      case "DeletePrice":
        body = {};
        break;
      case "BackfillPrices":
        body = {
          prices: [
            {
              pid: "",
              date: "2026-01-06",
              commodity: reqBody.commodity || "AAPL",
              price: {
                commodity: reqBody.currency || "USD",
                quantity: "185.00",
              },
            },
            {
              pid: "",
              date: "2026-01-13",
              commodity: reqBody.commodity || "AAPL",
              price: {
                commodity: reqBody.currency || "USD",
                quantity: "183.50",
              },
            },
          ],
          skippedCount: 1,
        };
        break;
      case "GetPortfolioHoldings":
        body = portfolioHoldings ?? mockPortfolioHoldings;
        break;
      case "GetPortfolioTimeseries":
        body = mockPortfolioTimeseries;
        break;
      case "GetPortfolioSettings":
        body = { excludedSymbols: [], excludedAccountPrefixes: [] };
        break;
      case "UpdatePortfolioSettings":
        body = {};
        break;
      case "GetStripeConfig":
        body = stripeEnabled
          ? {
              enabled: true,
              publishableKey: "pk_test_mock_key",
              linkedAccountCount: mockStripeLinkedAccounts.length,
              customerId: "cus_mock1234567890",
              dailyImportEnabled: true,
              lastDailyImportAt: "2026-05-15T08:30:00Z",
            }
          : {
              enabled: false,
              publishableKey: "",
              linkedAccountCount: 0,
              customerId: "",
              dailyImportEnabled: false,
              lastDailyImportAt: "",
            };
        break;
      case "SetStripeCustomerId":
        body = {};
        break;
      case "SetStripeDailyImportEnabled":
        body = {};
        break;
      case "CreateStripeLinkSession":
        body = { clientSecret: "fcsess_mock_secret_test" };
        break;
      case "CompleteStripeLinking":
        body = { linkedAccounts: mockStripeLinkedAccounts };
        break;
      case "ListStripeLinkedAccounts":
        body = { accounts: mockStripeLinkedAccounts };
        break;
      case "UnlinkStripeAccount":
        body = {};
        break;
      case "SetStripeAccountImportFrom": {
        const acct = mockStripeLinkedAccounts.find((a) => a.stripeAccountId === reqBody.stripeAccountId);
        body = { account: { ...acct, importFrom: reqBody.importFrom ?? "" } };
        break;
      }
      case "FetchStripeTransactions":
        body = { candidates: mockStripeImportCandidates };
        break;
      case "FetchAllStripeTransactions":
        body = {
          accountCandidates: [
            {
              account: mockStripeLinkedAccounts[0],
              candidates: mockStripeImportCandidates,
            },
            {
              account: mockStripeLinkedAccounts[1],
              candidates: [
                {
                  transaction: {
                    fid: "",
                    date: "2026-05-11",
                    description: "DIRECT DEPOSIT PAYROLL",
                    postings: [
                      {
                        account: "assets:savings:bofa",
                        amounts: [{ commodity: "USD", quantity: "2500.00" }],
                      },
                      {
                        account: "expenses:unknown",
                        amounts: [{ commodity: "USD", quantity: "-2500.00" }],
                      },
                    ],
                    tags: {},
                  },
                  isDuplicate: false,
                  matchedRuleId: "",
                  sourceId: "fctxn_payroll_0511",
                },
              ],
            },
          ],
        };
        break;
      case "ImportStripeTransactions":
        await fulfillStream(route, page, method, [{ result: { importedCount: 2, transactions: [] } }]);
        return;
      case "ImportAllStripeTransactions":
        await fulfillStream(route, page, method, [{ result: { importedCount: 3, transactions: [] } }]);
        return;
      case "RefreshStripeAccount":
        await fulfillStream(route, page, method, mockStripeRefreshMessages(reqBody.stripeAccountId || "fca_mock"));
        return;
      case "RefreshAllStripeAccounts":
        await fulfillStream(
          route,
          page,
          method,
          mockStripeLinkedAccounts.flatMap((acct) => mockStripeRefreshMessages(acct.stripeAccountId)),
        );
        return;
      case "GetAlphaVantageConfig":
        body = { apiKeyConfigured: true, apiKeyPreview: "ABCD..." };
        break;
      case "GetGeneralConfig":
        body = { timezone: "America/New_York", version: "v1.2.3" };
        break;
      case "GetNotificationConfig":
        body = { serverUrl: "https://ntfy.sh", topic: "float-alerts-x7k2", accessTokenConfigured: true, priority: 4 };
        break;
      case "UpdateNotificationConfig":
      case "SendTestNotification":
        body = {};
        break;
      case "GetAIConfig":
        body = aiEnabled
          ? {
              model: "anthropic/claude-sonnet-4-6",
              effectiveModel: "anthropic/claude-sonnet-4-6",
              prompt:
                "My accounts use kebab-case. Groceries go under expenses:food:groceries.",
              enabled: true,
            }
          : {
              model: "",
              effectiveModel: "anthropic/claude-3-haiku",
              prompt: "",
              enabled: false,
            };
        Object.assign(body, { decisionModel, defaultDecisionModel: "typesafe/jev-1.14" });
        break;
      case "SetAIDecisionModel":
        decisionModel = (reqBody.model ?? "").trim();
        body = {};
        break;
      case "ListSnapshots":
        body = { snapshots: mockSnapshots };
        break;
      case "GetSnapshotDiff": {
        const reqHash = reqBody.hash || "";
        body = mockSnapshotDiffs[reqHash] ?? { hash: reqHash, files: [] };
        break;
      }
      case "RestoreSnapshot":
        body = {};
        break;
      case "UndoSnapshot": {
        // Document changes are really reverted (and redone); anything else
        // only gets a new snapshot.
        const snapshot = nextSnapshot(page);
        documentStore.undo(reqBody.hash, snapshot);
        body = { snapshot, message: "undo: mocked change" };
        break;
      }
      case "BulkDeleteTransactions":
        await fulfillStream(route, page, method, [{ progress: { deleted: 1, total: 1 } }, { result: { deletedCount: 1 } }]);
        return;
      case "ExportJournal":
        body = {
          content: btoa("; mock journal export\n"),
          filename: "float-export-2026-06-27.journal",
        };
        break;
      case "RunHledgerQuery":
        body = {
          stdout: `              $  12,450.00  assets
              $   8,450.00    checking
              $   4,000.00    savings
             $  -1,230.00  liabilities
             $  -1,230.00    creditcard
--------------------
              $  11,220.00`,
          stderr: "",
          success: true,
          commandLine: "hledger -f /data/main.journal bal --depth 2",
        };
        break;
      default:
        if (!unmockedCalls.has(page)) unmockedCalls.set(page, new Set());
        unmockedCalls.get(page).add(method);
        body = {};
    }

    if (rpcMethods.get(method)?.methodKind === "server_streaming") {
      recordSchemaError(page, `${method} is server-streaming: mock it with fulfillStream, not a JSON body`);
    }
    // Connect unary trailers travel as "trailer-" prefixed headers.
    const headers = UNDOABLE_METHODS.has(method) ? { "trailer-float-snapshot": nextSnapshot(page) } : {};
    if (headers["trailer-float-snapshot"]) documentStore.remember(headers["trailer-float-snapshot"], documentsBefore);
    // Like floatd, count the transactions in a review session's snapshot. A
    // delete is a snapshot of its own, and the session goes on in a new one.
    const session = route.request().headers()["float-review-session"];
    if (session && method === "DeleteTransaction") reviewed.clear();
    if (session && ["BulkEditTransactions", "UpdateTransaction"].includes(method)) {
      if (!reviewed.has(session)) reviewed.set(session, new Set());
      for (const fid of reqBody.fids ?? [reqBody.fid]) reviewed.get(session).add(fid);
      headers["trailer-float-reviewed-transactions"] = String(reviewed.get(session).size);
    }
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      headers,
      body: JSON.stringify(body),
    });
  });
}
