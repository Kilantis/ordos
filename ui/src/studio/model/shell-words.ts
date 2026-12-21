// Shell words of a shortcut command, read and written in one canonical form.
// A command whose text is not that canonical form is not read: the studio
// keeps it as written rather than rewriting it.

// Characters a word may contain without quotes.
const plain = /^[A-Za-z0-9_./:=@%+,~-]+$/;

// The words of a command, or undefined when it uses anything beyond plain
// and single-quoted words separated by single spaces: variables,
// redirections, pipes, double quotes, escapes or several lines.
export function words(command: string): string[] | undefined {
  if (command === "") return [];
  const found: string[] = [];
  let at = 0;
  while (at < command.length) {
    if (command[at] === "'") {
      const end = command.indexOf("'", at + 1);
      if (end < 0) return undefined;
      let word = command.slice(at + 1, end);
      at = end + 1;
      // 'it'\''s' continues a single-quoted word with an escaped quote.
      while (command.startsWith("\\''", at)) {
        const next = command.indexOf("'", at + 3);
        if (next < 0) return undefined;
        word += "'" + command.slice(at + 3, next);
        at = next + 1;
      }
      found.push(word);
    } else {
      let end = command.indexOf(" ", at);
      if (end < 0) end = command.length;
      const word = command.slice(at, end);
      if (!plain.test(word)) return undefined;
      found.push(word);
      at = end;
    }
    if (at === command.length) break;
    if (command[at] !== " " || at + 1 === command.length) return undefined;
    at++;
  }
  return found;
}

// One word as the shell reads it back unchanged.
export function quote(word: string): string {
  if (plain.test(word)) return word;
  return `'${word.replaceAll("'", "'\\''")}'`;
}

export function line(list: string[]): string {
  return list.map(quote).join(" ");
}
