import type { WorkflowJob } from "./api";
import { declaredCompute, inheritCompute } from "./compute";

export type WorkflowValue = NonNullable<WorkflowJob["env"]>[string];

// A file's source: a WorkflowValue, {resource: path}, {prompt: name},
// {prompt: {variable: name}} or a list of text and prompt references.
export type FileValue = NonNullable<WorkflowJob["files"]>[string];

export type JobDefaults = Pick<
  WorkflowJob,
  | "image"
  | "workdir"
  | "runnerTags"
  | "env"
  | "files"
  | "access"
  | "compute"
  | "context"
  | "inheritContext"
>;

// Permission lists replace inherited lists; an empty list remains a denial.
// Plain boolean grants accumulate, matching the server's inheritance rules.
// Each declared compute amount replaces the inherited one.
export function inheritDefaults(
  base: JobDefaults,
  next: JobDefaults,
): JobDefaults {
  return {
    image: next.image || base.image,
    workdir: next.workdir || base.workdir,
    runnerTags: (next.runnerTags ?? base.runnerTags)?.slice(),
    compute: inheritCompute(base.compute, next.compute),
    env: { ...base.env, ...next.env },
    files: { ...base.files, ...next.files },
    context: inheritedContext(base.context, next),
    access: {
      read: {
        ...base.access?.read,
        ...next.access?.read,
        cache: base.access?.read?.cache || next.access?.read?.cache,
        entries: base.access?.read?.entries || next.access?.read?.entries,
      },
      write: {
        ...base.access?.write,
        ...next.access?.write,
        files: base.access?.write?.files || next.access?.write?.files,
        memory: base.access?.write?.memory || next.access?.write?.memory,
        scratch: base.access?.write?.scratch || next.access?.write?.scratch,
        output: base.access?.write?.output || next.access?.write?.output,
        cache: base.access?.write?.cache || next.access?.write?.cache,
        entries: base.access?.write?.entries || next.access?.write?.entries,
        element: base.access?.write?.element || next.access?.write?.element,
      },
    },
  };
}

export function declaredDefaults(source: JobDefaults): JobDefaults {
  const { image, workdir, runnerTags, env, files, access, context } = source;
  const compute = declaredCompute(source.compute);
  return {
    ...(image ? { image } : {}),
    ...(workdir ? { workdir } : {}),
    ...(runnerTags !== undefined ? { runnerTags: [...runnerTags] } : {}),
    ...(compute ? { compute } : {}),
    ...(env ? { env: structuredClone(env) } : {}),
    ...(files ? { files: structuredClone(files) } : {}),
    ...(access ? { access: structuredClone(access) } : {}),
    ...(context !== undefined ? { context: structuredClone(context) } : {}),
    ...(source.inheritContext !== undefined
      ? { inheritContext: source.inheritContext }
      : {}),
  };
}

// The context of a layer: its own after the inherited one, unless it
// declares inheritContext false.
function inheritedContext(
  base: JobDefaults["context"],
  next: JobDefaults,
): JobDefaults["context"] {
  const list = (value: JobDefaults["context"]) =>
    value === undefined ? [] : Array.isArray(value) ? value : [value];
  const own = list(next.context);
  const joined = next.inheritContext === false ? own : [...list(base), ...own];
  return joined.length ? joined : undefined;
}
