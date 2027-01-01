import { get } from "./http";
import type { Input, InputList, Output, OutputList } from "./contract";

export type { Input, Output };

export const runInput = (run: string) =>
  get<InputList>(`/runs/${encodeURIComponent(run)}/input`);

export const runOutputs = (run: string) =>
  get<OutputList>(`/runs/${encodeURIComponent(run)}/outputs`);
