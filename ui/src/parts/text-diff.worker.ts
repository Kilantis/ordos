import { lineDiff } from "./text-diff";

self.onmessage = (event: MessageEvent<{ before: string; after: string }>) => {
  const { before, after } = event.data;
  const encoder = new TextEncoder();
  if (
    encoder.encode(before).byteLength > 65536 ||
    encoder.encode(after).byteLength > 65536
  ) {
    self.postMessage(undefined);
    return;
  }
  self.postMessage(lineDiff(before, after));
};
