import { expect, it } from "vitest";
import { linger } from "./useLingering";

const key = (item: string) => item;

it("keeps what left in its place, and takes it back when it returns before it is gone", () => {
  const first = linger([], ["a", "b", "c"], key);
  const without = linger(first, ["a", "c"], key);
  expect(without.map(({ item, leaving }) => [item, leaving])).toEqual([["a", false], ["b", true], ["c", false]]);
  expect(linger(without, ["a", "c", "b"], key).map(({ item, leaving }) => [item, leaving])).toEqual([["a", false], ["c", false], ["b", false]]);
});
