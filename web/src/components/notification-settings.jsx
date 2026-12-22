import { useState } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { ledgerClient } from "../client.js";
import { queryKeys } from "../query-keys.js";
import { Loading } from "./loading.jsx";
import { ErrorBanner } from "./error-banner.jsx";
import { Section } from "./page.jsx";
import { ClearButton, ConfigState, Saved, SettingGroup, SettingGroups } from "./setting-group.jsx";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Form, FormField, FormActions } from "@/components/ui/form";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";

const MONO = "max-w-sm font-mono text-code placeholder:font-sans placeholder:text-control";

export function NotificationSettings() {
  const { data, isLoading, error } = useQuery({
    queryKey: queryKeys.notificationConfig(),
    queryFn: () => ledgerClient.getNotificationConfig({}),
  });

  return (
    <Section title="Notifications">
      <SettingGroups>
        <SettingGroup
          title="ntfy"
          description={
            <>
              Get a push notification when something fails in the background, such as the daily bank import or saving a
              snapshot. The same error is sent at most once a day. Subscribe to the topic in the{" "}
              <a
                href="https://ntfy.sh"
                target="_blank"
                rel="noreferrer"
                className="text-primary underline-offset-2 hover:underline"
              >
                ntfy
              </a>{" "}
              app.
            </>
          }
        >
          {error && <ErrorBanner error={error} />}
          {isLoading && <Loading />}
          {data && <NtfyForm config={data} />}
        </SettingGroup>
      </SettingGroups>
    </Section>
  );
}

function formValues(config) {
  return {
    topic: config.topic,
    serverUrl: config.serverUrl,
    priority: config.priority,
    includeDetails: config.includeDetails,
    includeRequestErrors: config.includeRequestErrors,
  };
}

// NtfyForm edits a copy of the saved config. The access token is write-only:
// it is sent only when typed or cleared, and otherwise kept by the server.
function NtfyForm({ config }) {
  const queryClient = useQueryClient();
  const [values, setValues] = useState(() => formValues(config));
  const [token, setToken] = useState("");
  const set = (patch) => {
    saveMutation.reset();
    testMutation.reset();
    setValues((v) => ({ ...v, ...patch }));
  };

  const saveMutation = useMutation({
    mutationFn: async (update) => {
      await ledgerClient.updateNotificationConfig(update);
      return queryClient.fetchQuery({
        queryKey: queryKeys.notificationConfig(),
        queryFn: () => ledgerClient.getNotificationConfig({}),
        staleTime: 0, // the default would return the config from before the save
      });
    },
    onSuccess: (saved) => {
      setValues(formValues(saved));
      setToken("");
    },
  });
  const testMutation = useMutation({ mutationFn: () => ledgerClient.sendTestNotification({}) });

  const saved = formValues(config);
  const dirty = token !== "" || Object.keys(saved).some((key) => saved[key] !== values[key]);
  const enabled = !!config.topic;

  function handleSave(e) {
    e.preventDefault();
    testMutation.reset();
    saveMutation.mutate({ ...values, accessToken: token || undefined });
  }

  function handleClearToken() {
    if (!confirm("Clear the ntfy access token?")) return;
    testMutation.reset();
    saveMutation.mutate({ ...saved, accessToken: "" });
  }

  return (
    <>
      {enabled ? (
        <ConfigState on>Notifications are on</ConfigState>
      ) : (
        <ConfigState>Notifications are off. Set a topic to turn them on.</ConfigState>
      )}
      <Form onSubmit={handleSave}>
        <FormField label="Topic" htmlFor="ntfy-topic">
          <Input
            id="ntfy-topic"
            placeholder="e.g. float-x7k2m9"
            autoComplete="off"
            value={values.topic}
            onChange={(e) => set({ topic: e.target.value })}
            className={MONO}
          />
          <p className="text-control text-muted-foreground">
            On ntfy.sh, anyone who knows an unreserved topic&apos;s name can read it, so pick one that is hard to guess.
            Leave empty to turn notifications off.
          </p>
        </FormField>
        <FormField label="Server" htmlFor="ntfy-server">
          <Input
            id="ntfy-server"
            type="url"
            placeholder="https://ntfy.sh"
            value={values.serverUrl}
            onChange={(e) => set({ serverUrl: e.target.value })}
            className={MONO}
          />
        </FormField>
        <FormField
          label={config.accessTokenConfigured ? "Replace access token" : "Access token (optional)"}
          htmlFor="ntfy-token"
        >
          <Input
            id="ntfy-token"
            type="password"
            autoComplete="off"
            placeholder={config.accessTokenConfigured ? "Leave empty to keep the current token" : "tk_..."}
            value={token}
            onChange={(e) => {
              set({});
              setToken(e.target.value);
            }}
            className={MONO}
          />
        </FormField>
        <FormField label="Priority" htmlFor="ntfy-priority">
          <NativeSelect
            id="ntfy-priority"
            value={String(values.priority)}
            onChange={(e) => set({ priority: Number(e.target.value) })}
          >
            <NativeSelectOption value="0">Default</NativeSelectOption>
            <NativeSelectOption value="1">Min</NativeSelectOption>
            <NativeSelectOption value="2">Low</NativeSelectOption>
            <NativeSelectOption value="3">Normal</NativeSelectOption>
            <NativeSelectOption value="4">High</NativeSelectOption>
            <NativeSelectOption value="5">Max</NativeSelectOption>
          </NativeSelect>
        </FormField>
        <Toggle
          id="ntfy-details"
          checked={values.includeDetails}
          onChange={(includeDetails) => set({ includeDetails })}
          label="Include error details"
          hint="Error text can quote account names and transactions."
        />
        <Toggle
          id="ntfy-requests"
          checked={values.includeRequestErrors}
          onChange={(includeRequestErrors) => set({ includeRequestErrors })}
          label="Also notify about failed requests"
          hint="Server errors from this app, agents and scripts, which already see the error themselves."
        />
        <FormActions align="start">
          <Button type="submit" variant="outline" disabled={!dirty} isLoading={saveMutation.isPending} loadingText="Saving…">
            Save notifications
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={!enabled || dirty}
            onClick={() => testMutation.mutate()}
            isLoading={testMutation.isPending}
            loadingText="Sending…"
          >
            Send test
          </Button>
        </FormActions>
        {saveMutation.isSuccess && !testMutation.isSuccess && <Saved>Notification settings saved.</Saved>}
        {testMutation.isSuccess && <Saved>Test notification sent.</Saved>}
      </Form>
      {saveMutation.error && <ErrorBanner error={saveMutation.error} />}
      {testMutation.error && <ErrorBanner error={testMutation.error} />}
      {config.accessTokenConfigured && (
        <ClearButton disabled={saveMutation.isPending} onClick={handleClearToken}>
          Clear access token
        </ClearButton>
      )}
    </>
  );
}

function Toggle({ id, checked, onChange, label, hint }) {
  return (
    <Label htmlFor={id} className="flex cursor-pointer items-start gap-2.5">
      <Checkbox id={id} checked={checked} onCheckedChange={(c) => onChange(c === true)} />
      <span className="flex flex-col gap-0.5">
        {label}
        <span className="text-control font-normal text-muted-foreground">{hint}</span>
      </span>
    </Label>
  );
}
