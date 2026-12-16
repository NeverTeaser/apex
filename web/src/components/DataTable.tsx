import { useState } from 'react';
import {
  flexRender, getCoreRowModel, getFilteredRowModel, getPaginationRowModel, getSortedRowModel,
  useReactTable, type ColumnDef, type SortingState,
} from '@tanstack/react-table';
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { CLS, Pager } from './ui';

export function DataTable<TData>({ data, columns, globalFilter = '', emptyText, pageSize = 10 }: {
  data: TData[]; columns: ColumnDef<TData, unknown>[]; globalFilter?: string; emptyText?: string; pageSize?: number;
}) {
  const { t } = useI18n();
  const emptyLabel = emptyText ?? t('暂无数据', 'No data');
  const [sorting, setSorting] = useState<SortingState>([]);
  const table = useReactTable({
    data, columns, state: { sorting, globalFilter }, onSortingChange: setSorting,
    getCoreRowModel: getCoreRowModel(), getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(), getPaginationRowModel: getPaginationRowModel(),
    initialState: { pagination: { pageSize } },
  });
  const rows = table.getRowModel().rows, totalFiltered = table.getFilteredRowModel().rows.length;
  const { pageIndex, pageSize: curSize } = table.getState().pagination;

  return (
    <div className={`overflow-hidden ${CLS.card}`}>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-left text-[13px]">
          <thead>
            {table.getHeaderGroups().map((hg) => (
              <tr key={hg.id} className="border-b border-slate-200 bg-slate-50/90 dark:border-zinc-800 dark:bg-zinc-950/60">
                {hg.headers.map((header) => {
                  const canSort = header.column.getCanSort(), sorted = header.column.getIsSorted();
                  return (
                    <th key={header.id} onClick={canSort ? header.column.getToggleSortingHandler() : undefined}
                      className={`whitespace-nowrap px-4 py-3 text-[11.5px] font-semibold tracking-wider text-slate-500 uppercase dark:text-zinc-400 ${canSort ? 'cursor-pointer select-none hover:text-slate-900 dark:hover:text-zinc-200' : ''}`}>
                      <div className="inline-flex items-center gap-1.5">
                        {!header.isPlaceholder && flexRender(header.column.columnDef.header, header.getContext())}
                        {canSort && (sorted === 'asc' ? <ArrowUp className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" /> : sorted === 'desc' ? <ArrowDown className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" /> : <ArrowUpDown className="h-3 w-3 opacity-40" />)}
                      </div>
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>
          <tbody className="divide-y divide-slate-200/80 dark:divide-zinc-800/80">
            {!rows.length ? <tr><td colSpan={columns.length} className="px-4 py-10 text-center text-sm text-slate-400 dark:text-zinc-500">{emptyLabel}</td></tr> : rows.map((row) => (
              <tr key={row.id} className="transition-colors hover:bg-slate-50/90 dark:hover:bg-zinc-800/40">
                {row.getVisibleCells().map((cell) => <td key={cell.id} className="px-4 py-3.5 align-middle">{flexRender(cell.column.columnDef.cell, cell.getContext())}</td>)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {totalFiltered > 0 && (
        <Pager className="border-t border-slate-200 bg-slate-50/70 px-4 py-2.5 dark:border-zinc-800 dark:bg-zinc-950/40" page={pageIndex} totalPages={Math.max(1, table.getPageCount())} total={totalFiltered} pageSize={curSize} pageSizes={[10, 20, 50]} onPage={(p) => table.setPageIndex(p)} onPageSize={(sz) => table.setPageSize(sz)} />
      )}
    </div>
  );
}
