import { FormActions, FormLayout, FormSection } from "@kentos/components/common/form-layout";
import { UnsavedChangesDialog, useUnsavedChanges } from "@kentos/components/common/unsaved-changes";
import { cn } from "@kentos/components/lib/utils";
import { Button } from "@kentos/components/ui/button";
import { useBlocker } from "@tanstack/react-router";
import {
  type ComponentProps,
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from "react";

/*
 * The one layout of every settings tab (project, organization, account):
 * subjects one under another, each with its heading at the start and its
 * fields or records beside it, divided by rules. On narrow screens the
 * heading moves above. Tabs that show data (releases, the audit log) use
 * TabHeader and the full width instead.
 */

const body = "max-w-6xl py-6 md:py-8";
// A form, then a section that does not belong to it (deleting): divided like the sections of one form.
const ruled = "[&>*+*]:border-t [&>*+*]:pt-8";

/** The body of a settings tab. */
export function SettingsBody({ className, ...props }: ComponentProps<"div">) {
  return <div className={cn("grid grid-cols-1 gap-8 *:min-w-0", ruled, body, className)} {...props} />;
}

// Whether something in the form was touched since it was opened or saved.
const ChangedContext = createContext({ changed: false, onSaved: () => {} });

/** The fields of a settings tab, saved together with `SettingsSave`. The browser checks required fields. */
export function SettingsForm({ onChange, children, ...props }: ComponentProps<typeof FormLayout>) {
  const [changed, setChanged] = useState(false);
  const onSaved = useCallback(() => setChanged(false), []);
  const state = useMemo(() => ({ changed, onSaved }), [changed, onSaved]);
  return (
    <FormLayout
      columns={1}
      noValidate={false}
      onChange={(e) => {
        setChanged(true);
        onChange?.(e);
      }}
      {...props}
    >
      <ChangedContext.Provider value={state}>{children}</ChangedContext.Provider>
    </FormLayout>
  );
}

/** One subject of a settings tab: its heading and, beside it, its fields or records. */
export function SettingsSection(props: Omit<ComponentProps<typeof FormSection>, "heading">) {
  return <FormSection heading="start" showState={false} {...props} />;
}

/** While `when`, asks before the tab or the page is left with what was not saved. */
export function LeaveGuard({ when }: { when: boolean }) {
  const { confirmLeave, dialogProps } = useUnsavedChanges(when);
  // The kit's guard has its own prompt for closing the browser tab.
  useBlocker({
    disabled: !when,
    enableBeforeUnload: false,
    shouldBlockFn: async () => !(await confirmLeave()),
  });
  return <UnsavedChangesDialog {...dialogProps} />;
}

/**
 * The save button of a `SettingsForm`: at its end, and once something has
 * changed a bar that stays in sight while a long form scrolls. Leaving the
 * tab or the page then asks first.
 */
export function SettingsSave({
  mutation: { isPending, isSuccess, submittedAt },
  children = "Kaydet",
}: {
  /** The mutation that saves the form. */
  mutation: { isPending: boolean; isSuccess: boolean; submittedAt: number };
  children?: ReactNode;
}) {
  const { changed, onSaved } = useContext(ChangedContext);
  // biome-ignore lint/correctness/useExhaustiveDependencies: submittedAt tells one save from the next.
  useEffect(() => {
    if (isSuccess) onSaved();
  }, [isSuccess, submittedAt, onSaved]);
  return (
    <FormActions
      sticky={changed}
      status={changed ? "Kaydedilmemiş değişiklikler var" : null}
      className={cn(
        "transition-[padding,background-color,border-color,box-shadow] duration-(--duration-fast)",
        // The tab's card, not the page, is behind the bar.
        changed
          ? "[--form-bleed:var(--card-p)] [--form-surface:var(--card)] md:[--form-bleed:var(--card-p)]"
          : "@2xl/form:border-transparent @2xl/form:bg-transparent @2xl/form:px-0 max-md:border-transparent",
      )}
    >
      <Button type="submit" loading={isPending} loadingText="Kaydediliyor…">
        {children}
      </Button>
      <LeaveGuard when={changed} />
    </FormActions>
  );
}

/** Something that cannot be undone: what happens, and the button that asks once more. */
export function DangerSection({
  title,
  children,
  action,
}: {
  title: string;
  /** What is lost. */
  children: ReactNode;
  action: ReactNode;
}) {
  return (
    <SettingsSection title={title}>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3 rounded-lg border border-destructive/35 px-4 py-4">
        <p className="min-w-0 flex-[1_1_20rem] text-muted-foreground text-sm leading-relaxed">{children}</p>
        {action}
      </div>
    </SettingsSection>
  );
}

/** Heading of a tab that shows data at full width. */
export function TabHeader({
  title,
  description,
  actions,
}: {
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
      <div className="min-w-0 max-w-3xl flex-[1_1_20rem]">
        <h2 className="font-semibold text-lg text-strong leading-snug tracking-tight">{title}</h2>
        {description ? (
          <p className="mt-0.5 text-muted-foreground text-sm leading-relaxed">{description}</p>
        ) : null}
      </div>
      {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  );
}
