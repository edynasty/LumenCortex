import { describe, expect, it } from "vitest";
import { advance, arrive, cutAt, fadeStart, LAG_MS, startPace, words } from "./live-reply-pace";

describe("pace", () => {
  it("gives a burst out evenly and shows all of it within the lag", () => {
    let pace = arrive(startPace(0, 0), 360, 0);
    const steps: number[] = [];
    for (let now = 36; now <= LAG_MS; now += 36) {
      const before = pace.at;
      pace = advance(pace, now);
      steps.push(pace.at - before);
    }
    expect(pace.at).toBe(360);
    expect(Math.max(...steps) - Math.min(...steps)).toBeLessThan(1);
    expect(pace.due).toEqual([]);
  });

  it("never holds a piece longer than the lag while more keeps arriving, and never goes back", () => {
    let pace = startPace(0, 0);
    const arrivals: [number, number][] = [];
    let length = 0;
    for (let now = 0; now < 4000; now += 16) {
      if (now % 240 === 0) { length += now % 960 === 0 ? 400 : 12; pace = arrive(pace, length, now); arrivals.push([length, now]); }
      const before = pace.at;
      pace = advance(pace, now);
      expect(pace.at).toBeGreaterThanOrEqual(before);
      const owed = arrivals.filter(([, at]) => at + LAG_MS + 16 <= now).at(-1)?.[0] ?? 0;
      expect(pace.at).toBeGreaterThanOrEqual(owed - 0.001);
    }
  });

  it("starts its clock again after a pause", () => {
    const rested = advance(arrive(startPace(0, 0), 10, 0), 1000);
    const pace = advance(arrive(rested, 110, 5000), 5016);
    expect(pace.at).toBeLessThan(20);
  });
});

describe("cutAt", () => {
  it("stops after whole words, and between any two characters of Chinese", () => {
    expect(cutAt("read the file", 6)).toBe(5);
    expect(cutAt("read the file", 13)).toBe(13);
    expect(cutAt("读取配置文件", 3)).toBe(3);
    expect(cutAt("用 merge 合并", 5)).toBe(2);
  });

  it("does not wait for the end of a very long word, and never splits a character", () => {
    expect(cutAt("a".repeat(200), 100)).toBe(100);
    expect(cutAt("好👩‍💻好", 3)).toBe(1);
  });

  it("starts a bounded fade at a whole word without splitting joined or combining characters", () => {
    for (const middle of ["read", "👩‍💻", "e\u0301", "好\ufe0f", "か\u3099", "好\u{e0100}"]) {
      const text = `先${middle}完成`;
      const at = fadeStart(text, middle.length + 1);
      expect(text.slice(at)).toBe("完成");
      expect(text.slice(0, at) + words(text.slice(at)).join("")).toBe(text);
    }
    expect(words("好\ufe0f中\u0301文")).toEqual(["好\ufe0f", "中\u0301", "文"]);
  });

  it("keeps kana marks and supplementary variation selectors attached at the fade boundary", () => {
    const tail = "字".repeat(95);
    for (const base of ["か\u3099", "字\u{e0100}"]) {
      const text = base + tail;
      expect(text.slice(fadeStart(text, 96))).toBe(tail);
      expect(words(base)).toEqual([base]);
      expect(cutAt(text, 1)).toBe(0);
    }
  });

  it("loses nothing between the pieces that fade in", () => {
    const text = "先读 `a.go`, then  编辑 it.\n完成 👍";
    expect(words(text).join("")).toBe(text);
  });
});
