import type { ReactNode } from 'react';
import { t } from './locale';

type InventoryProps<T> = {
  label: string;
  items: T[];
  columns: { label: string; render: (item: T) => ReactNode }[];
  actions: (item: T) => ReactNode;
};

// Keep the same table and focusable controls at all widths. Explicit roles
// preserve table navigation when rows switch to grid layout in WebKit.
export function InventoryTable<T extends { id: string }>({ label, items, columns, actions }: InventoryProps<T>) {
  return <div className="table-scroll inventory-scroll" tabIndex={0} role="region" aria-label={label}>
    <table className="inventory-table" role="table" aria-label={label}>
      <thead role="rowgroup"><tr role="row">
        {columns.map(column => <th key={column.label} role="columnheader" scope="col">{t(column.label)}</th>)}
        <th role="columnheader" scope="col"><span className="sr-only">{t('Actions')}</span></th>
      </tr></thead>
      <tbody role="rowgroup">{items.map(item => <tr key={item.id} role="row">
        {columns.map((column, index) => <td key={column.label} role="cell">
          {index > 0 && <span className="inventory-label" aria-hidden="true">{t(column.label)}</span>}
          <div>{column.render(item)}</div>
        </td>)}
        <td role="cell"><div className="inventory-actions">{actions(item)}</div></td>
      </tr>)}</tbody>
    </table>
  </div>;
}
