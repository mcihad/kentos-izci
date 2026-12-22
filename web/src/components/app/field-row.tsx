import type { ReactNode } from "react";

/**
 * `Field`s side by side in a dialog or a small form: two columns of the same
 * width, one where there is no room. Labels, controls and messages share the
 * lines of the row (the kit's form grid), so they stay level when a label
 * wraps or only one field has a hint or an error. A last field without a
 * partner takes the whole row.
 *
 * Never put `Field`s into a grid of your own: the taller one pulls the other
 * apart. `short` on both fields of a pair keeps them together on phones.
 */
export function FieldRow({ children }: { children: ReactNode }) {
  return (
    <div className="form-body">
      <div
        data-slot="field-row"
        data-columns={2}
        data-labels="top"
        className="form-grid [&>*:last-child:nth-child(odd)]:col-span-full"
      >
        {children}
      </div>
    </div>
  );
}
