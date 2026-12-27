import { useMemo, useState, type ReactNode } from 'react';
import {
  flexRender, getCoreRowModel, getFilteredRowModel, getPaginationRowModel, getSortedRowModel,
  useReactTable, type ColumnDef, type SortingState,
} from '@tanstack/react-table';
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { CLS, Pager } from './ui';

export function DataTable<TData>({
  data, columns, globalFilter = '', emptyText, emptyNode, pageSize = 10, hidePagination = false, footer, loading = false, tableClassName = '', flush = false,
}: {
  data: TData[]; columns: ColumnDef<TData, unknown>[]; globalFilter?: string; emptyText?: string; emptyNode?: ReactNode;
  pageSize?: number; hidePagination?: boolean; footer?: ReactNode; loading?: boolean; tableClassName?: string; flush?: boolean;
}) {
  const { t } = useI18n();
  const emptyLabel = emptyText ?? t('暂无数据', 'No data');
  const [sorting, setSorting] = useState<SortingState>([]);
  const pageSizes = useMemo(() => Array.from(new Set([10, 20, 50, pageSize])).sort((a, b) => a - b), [pageSize]);
  const useClientPagination = !hidePagination && footer === undefined;
  const table = useReactTable({
    data, columns, state: { sorting, globalFilter }, onSortingChange: setSorting,
    getCoreRowModel: getCoreRowModel(), getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    ...(useClientPagination ? { getPaginationRowModel: getPaginationRowModel(), initialState: { pagination: { pageSize } } } : {}),
  });
  const rows = table.getRowModel().rows, totalFiltered = table.getFilteredRowModel().rows.length;
  const { pageIndex, pageSize: curSize } = table.getState().pagination;

  const edgePad = flush ? 'first:pl-7 last:pr-7' : 'first:pl-4 last:pr-4';
  const wrapCls = flush
    ? 'overflow-hidden border-b border-zinc-200/90 bg-white dark:border-zinc-800 dark:bg-transparent'
    : 'overflow-hidden border-y border-zinc-200/90 bg-white dark:border-zinc-800 dark:bg-transparent';

  return (
    <div className={wrapCls}>
      <div className="overflow-x-auto">
        <table className={`w-full border-collapse text-left text-[13px] ${tableClassName}`}>
          <thead>
            {table.getHeaderGroups().map((hg) => (
              <tr key={hg.id} className="border-b border-zinc-200/90 bg-[#fafafa] dark:border-zinc-800 dark:bg-zinc-900/40">
                {hg.headers.map((header) => {
                  const canSort = header.column.getCanSort(), sorted = header.column.getIsSorted();
                  const meta = header.column.columnDef.meta as { className?: string; align?: 'left' | 'center' | 'right' } | undefined;
                  const colCls = meta?.className || '';
                  const align = meta?.align ?? (header.column.id === 'actions' ? 'center' : 'left');
                  const alignCls = align === 'center' ? 'text-center' : align === 'right' ? 'text-right' : '';
                  const ariaSort = !canSort ? undefined : sorted === 'asc' ? 'ascending' : sorted === 'desc' ? 'descending' : 'none';
                  return (
                    <th key={header.id} aria-sort={ariaSort}
                      className={`whitespace-nowrap px-3 py-2 ${edgePad} text-[11.5px] font-medium text-zinc-500 dark:text-zinc-400 ${alignCls} ${colCls}`}>
                      {canSort ? (
                        <button
                          type="button"
                          onClick={header.column.getToggleSortingHandler()}
                          className="inline-flex cursor-pointer select-none items-center gap-1 px-0.5 transition-colors hover:text-zinc-950 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-zinc-900/20 dark:hover:text-zinc-100"
                        >
                          {!header.isPlaceholder && flexRender(header.column.columnDef.header, header.getContext())}
                          {sorted === 'asc' ? <ArrowUp className="h-3 w-3 text-zinc-900 dark:text-zinc-100" /> : sorted === 'desc' ? <ArrowDown className="h-3 w-3 text-zinc-900 dark:text-zinc-100" /> : <ArrowUpDown className="h-3 w-3 opacity-40" />}
                        </button>
                      ) : (
                        <div className="inline-flex items-center gap-1">
                          {!header.isPlaceholder && flexRender(header.column.columnDef.header, header.getContext())}
                        </div>
                      )}
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>
          <tbody className="divide-y divide-zinc-200/70 dark:divide-zinc-800/75">
            {loading && !rows.length ? (
              Array.from({ length: 4 }, (_, idx) => (
                <tr key={`sk-${idx}`} aria-hidden="true">
                  {columns.map((_, ci) => (
                    <td key={ci} className={`px-3 py-3 ${edgePad}`}>
                      <div className="h-4 w-3/4 animate-pulse bg-zinc-200/70 dark:bg-zinc-800" />
                    </td>
                  ))}
                </tr>
              ))
            ) : !rows.length ? (
              <tr>
                <td colSpan={columns.length} className={emptyNode ? 'p-0' : 'px-4 py-10 text-center text-xs text-zinc-500 dark:text-zinc-400'}>
                  {emptyNode ?? emptyLabel}
                </td>
              </tr>
            ) : rows.map((row) => (
              <tr key={row.id} className="transition-colors hover:bg-zinc-50/75 dark:hover:bg-zinc-900/50">
                {row.getVisibleCells().map((cell) => {
                  const meta = cell.column.columnDef.meta as { className?: string; align?: 'left' | 'center' | 'right' } | undefined;
                  const colCls = meta?.className || '';
                  const align = meta?.align ?? (cell.column.id === 'actions' ? 'center' : 'left');
                  const alignCls = align === 'center'
                    ? 'text-center [&>div]:mx-auto [&>div]:justify-center [&>button]:mx-auto'
                    : align === 'right'
                      ? 'text-right [&>div]:ml-auto [&>div]:justify-end'
                      : '';
                  return <td key={cell.id} className={`px-3 py-2.5 ${edgePad} align-middle ${alignCls} ${colCls}`}>{flexRender(cell.column.columnDef.cell, cell.getContext())}</td>;
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {footer !== undefined ? footer : (!hidePagination && totalFiltered > 0 && (
        <Pager className={`border-t border-zinc-200/80 bg-[#fafafa] py-2.5 dark:border-zinc-800 dark:bg-zinc-950/40 ${flush ? 'px-7' : 'px-4'}`} page={pageIndex} totalPages={Math.max(1, table.getPageCount())} total={totalFiltered} pageSize={curSize} pageSizes={pageSizes} onPage={(p) => table.setPageIndex(p)} onPageSize={(sz) => table.setPageSize(sz)} />
      ))}
    </div>
  );
}
