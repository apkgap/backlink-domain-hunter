import test from "node:test";
import assert from "node:assert/strict";
import {
  clampPage,
  getTotalPages,
  paginationWindow,
} from "../src/lib/pagination.ts";

const L = "ellipsis-left";
const R = "ellipsis-right";

test("getTotalPages", () => {
  const cases = [
    { totalCount: 0, pageSize: 50, want: 1 },
    { totalCount: 1, pageSize: 50, want: 1 },
    { totalCount: 50, pageSize: 50, want: 1 },
    { totalCount: 51, pageSize: 50, want: 2 },
    { totalCount: 236, pageSize: 50, want: 5 },
    { totalCount: 236, pageSize: 100, want: 3 },
    { totalCount: 1000, pageSize: 50, want: 20 },
    { totalCount: 20000, pageSize: 100, want: 200 },
    { totalCount: -5, pageSize: 50, want: 1 },
    { totalCount: 100, pageSize: 0, want: 1 },
    { totalCount: NaN, pageSize: 50, want: 1 },
  ];
  for (const c of cases) {
    assert.equal(
      getTotalPages(c.totalCount, c.pageSize),
      c.want,
      `getTotalPages(${c.totalCount}, ${c.pageSize})`,
    );
  }
});

test("clampPage", () => {
  const cases = [
    { page: 0, totalPages: 20, want: 1 },
    { page: -3, totalPages: 20, want: 1 },
    { page: 1, totalPages: 20, want: 1 },
    { page: 7, totalPages: 20, want: 7 },
    { page: 20, totalPages: 20, want: 20 },
    { page: 21, totalPages: 20, want: 20 },
    { page: 999, totalPages: 20, want: 20 },
    { page: 3.7, totalPages: 20, want: 3 },
    { page: NaN, totalPages: 20, want: 1 },
    { page: Infinity, totalPages: 20, want: 1 },
    { page: 5, totalPages: 1, want: 1 },
    { page: 5, totalPages: 0, want: 1 },
    { page: 5, totalPages: NaN, want: 1 },
  ];
  for (const c of cases) {
    assert.equal(
      clampPage(c.page, c.totalPages),
      c.want,
      `clampPage(${c.page}, ${c.totalPages})`,
    );
  }
});

test("paginationWindow ellipsis placement and bounds", () => {
  const cases = [
    { current: 1, total: 1, want: [1] },
    { current: 1, total: 5, want: [1, 2, 3, 4, 5] },
    { current: 3, total: 7, want: [1, 2, 3, 4, 5, 6, 7] },
    { current: 1, total: 8, want: [1, 2, 3, 4, 5, R, 8] },
    { current: 4, total: 8, want: [1, L, 3, 4, 5, R, 8] },
    { current: 8, total: 8, want: [1, L, 4, 5, 6, 7, 8] },
    { current: 1, total: 20, want: [1, 2, 3, 4, 5, R, 20] },
    { current: 2, total: 20, want: [1, 2, 3, 4, 5, R, 20] },
    { current: 3, total: 20, want: [1, 2, 3, 4, 5, R, 20] },
    { current: 4, total: 20, want: [1, L, 3, 4, 5, R, 20] },
    { current: 5, total: 20, want: [1, L, 4, 5, 6, R, 20] },
    { current: 6, total: 20, want: [1, L, 5, 6, 7, R, 20] },
    { current: 17, total: 20, want: [1, L, 16, 17, 18, R, 20] },
    { current: 18, total: 20, want: [1, L, 16, 17, 18, 19, 20] },
    { current: 20, total: 20, want: [1, L, 16, 17, 18, 19, 20] },
    { current: 0, total: 20, want: [1, 2, 3, 4, 5, R, 20] },
    { current: 99, total: 20, want: [1, L, 16, 17, 18, 19, 20] },
    { current: NaN, total: 20, want: [1, 2, 3, 4, 5, R, 20] },
    { current: 5, total: 0, want: [1] },
    { current: 5, total: 200, want: [1, L, 4, 5, 6, R, 200] },
  ];
  for (const c of cases) {
    assert.deepEqual(
      paginationWindow(c.current, c.total),
      c.want,
      `paginationWindow(${c.current}, ${c.total})`,
    );
  }
});

test("paginationWindow always keeps first, last and current visible", () => {
  for (const total of [1, 2, 7, 8, 9, 20, 50, 200]) {
    for (let current = 1; current <= total; current++) {
      const items = paginationWindow(current, total);
      const pages = items.filter((i) => typeof i === "number");
      assert.ok(pages.includes(1), `first missing (total=${total}, cur=${current})`);
      assert.ok(pages.includes(total), `last missing (total=${total}, cur=${current})`);
      assert.ok(pages.includes(current), `current missing (total=${total}, cur=${current})`);
      assert.equal(new Set(pages).size, pages.length, "duplicate page numbers");
      const sorted = [...pages].sort((a, b) => a - b);
      assert.deepEqual(pages, sorted, "pages out of order");
      assert.ok(items.length <= 7, `too many slots: ${items.length}`);
    }
  }
});