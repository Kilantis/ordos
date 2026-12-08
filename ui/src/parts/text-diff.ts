// Bound the number of inserted and removed lines a comparison looks for: the
// work grows with the size of the texts times this number of changes, and
// its memory with the square of the changes.
export const maxDiffEdits = 4000;

export interface DiffLine {
  type: "context" | "add" | "remove";
  text: string;
}

function splitLines(text: string): string[] {
  return text === "" ? [] : text.split("\n");
}

/** Line differences with Myers' algorithm: a shortest list of removed and
 * added lines. Returns undefined when the texts differ by more than
 * maxDiffEdits lines. */
export function lineDiff(
  before: string,
  after: string,
): DiffLine[] | undefined {
  const beforeLines = splitLines(before);
  const afterLines = splitLines(after);
  const beforeCount = beforeLines.length;
  const afterCount = afterLines.length;
  if (Math.abs(beforeCount - afterCount) > maxDiffEdits) return undefined;
  const offset = maxDiffEdits + 1;
  // furthest[offset + k] is the furthest line of `before` reached on diagonal k
  // (k = line of before − line of after); trace keeps furthest after each round.
  const furthest = new Int32Array(2 * offset + 1);
  const trace: Int32Array[] = [];
  let editDistance = -1;
  for (
    let d = 0;
    d <= Math.min(beforeCount + afterCount, maxDiffEdits) && editDistance < 0;
    d++
  ) {
    for (let k = -d; k <= d; k += 2) {
      let x =
        k === -d ||
        (k !== d && furthest[offset + k - 1] < furthest[offset + k + 1])
          ? furthest[offset + k + 1]
          : furthest[offset + k - 1] + 1;
      let y = x - k;
      while (
        x < beforeCount &&
        y < afterCount &&
        beforeLines[x] === afterLines[y]
      ) {
        x++;
        y++;
      }
      furthest[offset + k] = x;
      if (x >= beforeCount && y >= afterCount) {
        editDistance = d;
        break;
      }
    }
    trace.push(furthest.slice(offset - d - 1, offset + d + 2));
  }
  if (editDistance < 0) return undefined;

  // Walk the rounds backwards from the end of both texts.
  const lines: DiffLine[] = [];
  let x = beforeCount;
  let y = afterCount;
  for (let d = editDistance; d > 0; d--) {
    const previous = trace[d - 1];
    // previous holds diagonals −d…d of round d−1 at indexes 0…2d.
    const at = (k: number) => previous[k + d];
    const k = x - y;
    const down = k === -d || (k !== d && at(k - 1) < at(k + 1));
    const fromK = down ? k + 1 : k - 1;
    const fromX = at(fromK);
    const fromY = fromX - fromK;
    while (x > fromX + (down ? 0 : 1) && y > fromY + (down ? 1 : 0)) {
      lines.push({ type: "context", text: beforeLines[--x] });
      y--;
    }
    if (down) lines.push({ type: "add", text: afterLines[--y] });
    else lines.push({ type: "remove", text: beforeLines[--x] });
  }
  while (x > 0) {
    lines.push({ type: "context", text: beforeLines[--x] });
    y--;
  }
  return lines.reverse();
}
