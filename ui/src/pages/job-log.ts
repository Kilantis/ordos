import type { LogRecord } from "../api/api";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

export interface CommandLog {
  index: number;
  line: number;
  text: string;
  started?: string;
  durationMillis?: number;
  exitCode?: number;
  output: LogRecord[];
  state: "Pending" | "Running" | "Finished" | "Interrupted";
}

export function groupCommandLogs(
  records: LogRecord[],
  fallback: string[],
  ended: boolean,
): CommandLog[] {
  const commands =
    records.find((record) => record.type === "job")?.commands ?? fallback;
  const groups: CommandLog[] = commands.map((text, index) => ({
    index,
    line: 0,
    text,
    output: [],
    state: "Pending",
  }));
  for (const record of records) {
    if (!["command", "output", "command stats"].includes(record.type)) continue;
    const index = record.command ?? 0;
    const group =
      groups[index] ??
      (groups[index] = {
        index,
        line: 0,
        text: messages[currentLanguage()].command(index + 1),
        output: [],
        state: "Pending",
      });
    if (record.type === "command") group.started = record.at;
    if (record.type === "output") group.output.push(record);
    if (record.type === "command stats") {
      group.durationMillis = record.durationMillis;
      group.exitCode = record.exitCode;
      group.state = "Finished";
    } else if (group.state !== "Finished")
      group.state = ended ? "Interrupted" : "Running";
  }
  let line = 1;
  return groups.filter(Boolean).map((group) => {
    group.line = line;
    line += group.text.split("\n").length + group.output.length;
    return group;
  });
}

const messages = defineMessages({
  en: {
    command: (number: number) => `Command ${number}`,
  },
  fr: {
    command: (number) => `Commande ${number}`,
  },
});
