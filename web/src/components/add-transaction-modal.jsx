import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { ledgerClient } from "../client.js";
import { queryKeys, invalidateLedgerQueries } from "../query-keys.js";
import { todayStr } from "../format.js";
import { PostingFields, toPostingInput } from "./posting-fields.jsx";
import { TagEditor } from "./tag-editor.jsx";
import { ErrorBanner } from "./error-banner.jsx";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Combobox } from "@/components/ui/combobox";
import { Form, FormField, FormActions } from "@/components/ui/form";
import {
  ResponsiveDialog,
  ResponsiveDialogContent,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/ui/responsive-dialog";

// Above this many templates the picker switches from a row of pill buttons
// to a searchable dropdown so it doesn't overwhelm the form.
const TEMPLATE_PILL_LIMIT = 6;

function defaultPostings(initialPostings) {
  if (initialPostings && initialPostings.length >= 2) {
    return initialPostings.map((p) => ({
      account: p.account || "",
      commodity: p.commodity || "",
      quantity: p.quantity || "",
      ...(p.cost ? { cost: p.cost } : {}),
      ...(p.lot ? { lot: p.lot } : {}),
      // Duplicating a virtual posting must not turn it into a real one.
      ...(p.type ? { type: p.type } : {}),
    }));
  }
  return [
    { account: "", commodity: "", quantity: "" },
    { account: "", commodity: "", quantity: "" },
  ];
}

function postingsFromTemplate(template) {
  return template.postings.map((p) => ({
    account: p.account || "",
    commodity: p.commodity || "",
    quantity: p.defaultQuantity || "",
  }));
}

function TemplatePicker({ templates, selectedId, onSelect }) {
  if (templates.length > TEMPLATE_PILL_LIMIT) {
    return (
      <Combobox
        value={selectedId}
        onChange={onSelect}
        options={templates.map((t) => ({ value: t.id, label: t.name }))}
        placeholder="Choose a template…"
        clearable
        clearLabel="No template"
        searchPlaceholder="Search templates..."
        emptyMessage="No template found."
      />
    );
  }
  return (
    <div className="flex flex-wrap gap-1.5">
      {templates.map((t) => (
        <Button
          key={t.id}
          type="button"
          size="xs"
          variant="outline"
          aria-pressed={selectedId === t.id}
          onClick={() => onSelect(selectedId === t.id ? "" : t.id)}
          className="aria-pressed:border-primary/40 aria-pressed:bg-accent aria-pressed:text-foreground"
        >
          {t.name}
        </Button>
      ))}
    </div>
  );
}

export function AddTransactionForm({ onSuccess, initialValues }) {
  const queryClient = useQueryClient();
  const [date, setDate] = useState(todayStr);
  const [description, setDescription] = useState(initialValues?.description || "");
  const [postings, setPostings] = useState(() => defaultPostings(initialValues?.postings));
  const [tags, setTags] = useState(() => initialValues?.tags || {});
  const [selectedTemplateId, setSelectedTemplateId] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState(null);

  const { data: accountsData } = useQuery({
    queryKey: queryKeys.accounts(),
    queryFn: () => ledgerClient.listAccounts({}),
  });

  // Templates only make sense when starting a fresh transaction, not when
  // duplicating an existing one (initialValues already seeds the form).
  const { data: templatesData } = useQuery({
    queryKey: queryKeys.templates(),
    queryFn: () => ledgerClient.listTemplates({}),
    enabled: !initialValues,
  });
  const templates = templatesData?.templates ?? [];

  function applyTemplate(id) {
    setSelectedTemplateId(id);
    const template = templates.find((t) => t.id === id);
    if (!template) return;
    setDescription([template.payee, template.note].filter(Boolean).join(" | "));
    setPostings(postingsFromTemplate(template));
    setTags(template.tags || {});
  }

  async function handleSubmit(e) {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      const postingInputs = postings
        .filter((p) => p.account.trim())
        .map(toPostingInput);
      if (postingInputs.length < 2) throw new Error("At least 2 postings are required.");
      await ledgerClient.addTransaction({
        date,
        description: description.trim(),
        postings: postingInputs,
        tags,
      });
      invalidateLedgerQueries(queryClient);
      onSuccess?.();
    } catch (err) {
      setError(err);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Form onSubmit={handleSubmit}>
      {error && <ErrorBanner error={error} />}
      {!initialValues && templates.length > 0 && (
        <FormField label="Start from a template" hint="optional" className="border-b border-border pb-4">
          <TemplatePicker
            templates={templates}
            selectedId={selectedTemplateId}
            onSelect={applyTemplate}
          />
        </FormField>
      )}
      <div className="grid gap-4 sm:grid-cols-[11rem_minmax(0,1fr)]">
        <FormField label="Date" htmlFor="txn-date">
          <Input
            id="txn-date"
            type="date"
            value={date}
            onChange={(e) => setDate(e.target.value)}
            required
          />
        </FormField>
        <FormField label="Description" htmlFor="txn-description">
          <Input
            id="txn-description"
            type="text"
            placeholder="e.g. Grocery store"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            required
          />
        </FormField>
      </div>
      <FormField label="Postings">
        <PostingFields
          postings={postings}
          onChange={setPostings}
          accounts={accountsData?.accounts || []}
        />
      </FormField>
      <FormField label="Tags">
        <TagEditor value={tags} onChange={setTags} />
      </FormField>
      {/* In the phone drawer (capped at 80vh) the submit button stays pinned
          to the bottom of the scrolling form. */}
      <FormActions className="max-md:sticky max-md:bottom-0 max-md:z-10 max-md:-mx-4 max-md:border-t max-md:border-border max-md:bg-popover max-md:px-4 max-md:py-3">
        <Button type="submit" isLoading={submitting} loadingText="Adding…">
          Add transaction
        </Button>
      </FormActions>
    </Form>
  );
}

export function AddTransactionModal({ open, onOpenChange, initialValues }) {
  const [success, setSuccess] = useState(false);
  const closeTimer = useRef(null);

  useEffect(() => () => clearTimeout(closeTimer.current), []);

  function handleOpenChange(next) {
    // A pending auto-close must not close a dialog the user has since reopened.
    clearTimeout(closeTimer.current);
    if (!next) setSuccess(false);
    onOpenChange(next);
  }

  function handleSuccess() {
    setSuccess(true);
    closeTimer.current = setTimeout(() => handleOpenChange(false), 1000);
  }

  return (
    <ResponsiveDialog open={open} onOpenChange={handleOpenChange}>
      <ResponsiveDialogContent size="lg" showCloseButton>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{initialValues ? "Duplicate transaction" : "Add transaction"}</ResponsiveDialogTitle>
        </ResponsiveDialogHeader>
        {success ? (
          <p role="status" className="flex items-center gap-2 py-6 text-body font-medium">
            <span className="inline-flex size-5 items-center justify-center rounded-full bg-accent text-primary">
              <Check className="size-3.5" />
            </span>
            Transaction added
          </p>
        ) : (
          <AddTransactionForm onSuccess={handleSuccess} initialValues={initialValues} />
        )}
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
