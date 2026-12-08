import { expect, test } from "vitest";
import { encodeBase64Url } from "./base64url";

test("encodes UTF-8 content into an unpadded, URL-safe path segment", () => {
  expect(encodeBase64Url("toto")).toBe("dG90bw");
  // Path segments must omit base64 separators and padding.
  const encoded = encodeBase64Url("a/b+déjà vu?");
  expect(encoded).not.toMatch(/[+/=]/);
  expect(encoded).toMatch(/^[A-Za-z0-9_-]+$/);
});
