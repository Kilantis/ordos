import type { LifecyclePreviewOutputBody, LifecycleRule } from "./contract";
import { mutate } from "./http";

// How many items each rule matches now, in the order of the rules.
export function previewLifecycle(rules: LifecycleRule[]) {
  return mutate<LifecyclePreviewOutputBody>(
    "POST",
    "/settings:previewLifecycle",
    { body: { rules } },
  );
}
