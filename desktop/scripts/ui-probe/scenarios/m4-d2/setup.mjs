// D4-2's program to debug: a small C program in the fixture project, built with debug information so
// lldb-dap can stop on its lines. `build/app [seconds]` adds 1+2+3 through add(), prints the total and
// then sleeps the given number of seconds (a target that stays alive for the stop, detach and lost
// cases). The line numbers below are what the steps assert.
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const SOURCE = `#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

static int add(int a, int b) {
  int sum = a + b;
  return sum;
}

int main(int argc, char **argv) {
  int total = 0;
  for (int i = 1; i <= 3; i++) {
    total = add(total, i);
  }
  printf("total=%d\\n", total);
  int seconds = argc > 1 ? atoi(argv[1]) : 0;
  for (int s = 0; s < seconds; s++) sleep(1);
  return 0;
}
`;

export const LINES = { addBody: 6, addReturn: 7, loopCall: 13, print: 15 };

export default async function setup({ project, sh }) {
  mkdirSync(join(project, "build"), { recursive: true });
  writeFileSync(join(project, "src/main.c"), SOURCE);
  sh("/usr/bin/xcrun", ["clang", "-g", "-O0", "-o", join(project, "build/app"), join(project, "src/main.c")]);
  const run = sh(join(project, "build/app"), []);
  return { program: "build/app", source: "src/main.c", lines: LINES, ranAlone: run, clang: sh("/usr/bin/xcrun", ["clang", "--version"]).split("\n")[0], lldbDap: sh("/usr/bin/xcrun", ["--find", "lldb-dap"]) };
}
