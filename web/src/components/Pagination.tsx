"use client";

export const DEFAULT_PAGE_SIZE = 30;

export interface PaginationProps {
  currentPage: number;
  totalItems: number;
  pageSize?: number;
  onPageChange: (page: number) => void;
  ariaLabel?: string;
}

type PageItem = number | "ellipsis";

function buildPageItems(currentPage: number, totalPages: number): PageItem[] {
  const candidates = new Set<number>([1, totalPages]);
  for (let p = currentPage - 1; p <= currentPage + 1; p += 1) {
    if (p >= 1 && p <= totalPages) {
      candidates.add(p);
    }
  }

  const sortedPages = Array.from(candidates).sort((a, b) => a - b);
  const items: PageItem[] = [];

  for (let i = 0; i < sortedPages.length; i += 1) {
    const page = sortedPages[i];
    if (i > 0) {
      const prev = sortedPages[i - 1];
      if (page - prev === 2) {
        items.push(prev + 1);
      } else if (page - prev > 2) {
        items.push("ellipsis");
      }
    }
    items.push(page);
  }

  return items;
}

export function Pagination({
  currentPage,
  totalItems,
  pageSize = DEFAULT_PAGE_SIZE,
  onPageChange,
  ariaLabel = "ページネーション",
}: PaginationProps) {
  const effectivePageSize = Math.max(1, pageSize);
  const totalPages = Math.ceil(totalItems / effectivePageSize);

  if (totalItems <= effectivePageSize || totalPages <= 1) {
    return null;
  }

  const safePage = Math.min(Math.max(1, currentPage), totalPages);
  const startItem = (safePage - 1) * effectivePageSize + 1;
  const endItem = Math.min(safePage * effectivePageSize, totalItems);
  const pageItems = buildPageItems(safePage, totalPages);

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 pt-1 text-xs">
      <p className="text-black/60 dark:text-white/60">
        {startItem}〜{endItem}件 / 全{totalItems}件
      </p>
      <nav aria-label={ariaLabel} className="flex flex-wrap items-center gap-1">
        <button
          type="button"
          onClick={() => onPageChange(safePage - 1)}
          disabled={safePage <= 1}
          className="rounded border border-black/15 px-2.5 py-1 hover:bg-black/5 disabled:cursor-not-allowed disabled:opacity-40 dark:border-white/20 dark:hover:bg-white/10"
        >
          ← 前へ
        </button>

        {pageItems.map((item, idx) => {
          if (item === "ellipsis") {
            return (
              <span
                key={`ellipsis-${idx}`}
                aria-hidden="true"
                className="px-1.5 py-1 text-black/50 dark:text-white/50"
              >
                …
              </span>
            );
          }

          const isCurrent = item === safePage;
          return (
            <button
              key={item}
              type="button"
              onClick={() => onPageChange(item)}
              aria-current={isCurrent ? "page" : undefined}
              className={
                isCurrent
                  ? "min-w-8 rounded border border-foreground bg-foreground px-2 py-1 font-medium text-background"
                  : "min-w-8 rounded border border-black/15 px-2 py-1 hover:bg-black/5 dark:border-white/20 dark:hover:bg-white/10"
              }
            >
              {item}
            </button>
          );
        })}

        <button
          type="button"
          onClick={() => onPageChange(safePage + 1)}
          disabled={safePage >= totalPages}
          className="rounded border border-black/15 px-2.5 py-1 hover:bg-black/5 disabled:cursor-not-allowed disabled:opacity-40 dark:border-white/20 dark:hover:bg-white/10"
        >
          次へ →
        </button>
      </nav>
    </div>
  );
}
