export type PageItem = number | "ellipsis-left" | "ellipsis-right";

export function getTotalPages(totalCount: number, pageSize: number): number {
  if (!Number.isFinite(totalCount) || totalCount <= 0) return 1;
  if (!Number.isFinite(pageSize) || pageSize <= 0) return 1;
  return Math.max(1, Math.ceil(totalCount / pageSize));
}

export function clampPage(page: number, totalPages: number): number {
  const total = Number.isFinite(totalPages)
    ? Math.max(1, Math.floor(totalPages))
    : 1;
  if (!Number.isFinite(page)) return 1;
  return Math.min(Math.max(1, Math.floor(page)), total);
}

export function paginationWindow(
  currentPage: number,
  totalPages: number,
  siblingCount = 1,
): PageItem[] {
  const total = Number.isFinite(totalPages)
    ? Math.max(1, Math.floor(totalPages))
    : 1;
  const current = clampPage(currentPage, total);
  const siblings = Number.isFinite(siblingCount)
    ? Math.max(0, Math.floor(siblingCount))
    : 1;
  const range = (start: number, end: number): number[] =>
    Array.from({ length: end - start + 1 }, (_, i) => start + i);

  if (total <= siblings * 2 + 5) return range(1, total);

  const left = Math.max(current - siblings, 1);
  const right = Math.min(current + siblings, total);
  const showLeftEllipsis = left > 2;
  const showRightEllipsis = right < total - 1;

  if (!showLeftEllipsis && showRightEllipsis) {
    return [...range(1, 3 + siblings * 2), "ellipsis-right", total];
  }
  if (showLeftEllipsis && !showRightEllipsis) {
    return [1, "ellipsis-left", ...range(total - (2 + siblings * 2), total)];
  }
  return [1, "ellipsis-left", ...range(left, right), "ellipsis-right", total];
}