import { useRef, useState } from "react";
import { defineMessages, useMessages } from "../i18n";
import { Button } from "./Button";

export function FileDropzone({
  onSelect,
  file,
  disabled = false,
  label,
}: {
  onSelect: (file: File) => void;
  file?: File;
  disabled?: boolean;
  label?: string;
}) {
  const text = useMessages(messages);
  const picker = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const [error, setError] = useState("");
  const isDisabled = () => disabled || picker.current?.matches(":disabled");
  const select = (files: FileList | null) => {
    if (isDisabled() || !files?.length) return;
    if (files.length !== 1) {
      setError(text.oneFile);
      return;
    }
    setError("");
    onSelect(files[0]);
  };
  return (
    <div
      className={`ds-file-dropzone${over ? " ds-file-dropzone--over" : ""}`}
      onDragOver={(event) => {
        event.preventDefault();
        if (!isDisabled()) setOver(true);
      }}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null))
          setOver(false);
      }}
      onDrop={(event) => {
        event.preventDefault();
        setOver(false);
        select(event.dataTransfer.files);
      }}
    >
      <span
        className={`ds-file-dropzone__label${file ? "" : " ds-file-dropzone__instruction"}`}
      >
        {file ? file.name : (label ?? text.drop)}
      </span>
      <Button disabled={disabled} onClick={() => picker.current?.click()}>
        {file ? text.chooseAnother : text.choose}
      </Button>
      <input
        ref={picker}
        hidden
        type="file"
        aria-label={text.choose}
        disabled={disabled}
        onChange={(event) => {
          select(event.target.files);
          event.target.value = "";
        }}
      />
      {error && <span role="alert">{error}</span>}
    </div>
  );
}

const messages = defineMessages({
  en: {
    drop: "Drop a file here",
    oneFile: "Choose one file at a time.",
    choose: "Choose file",
    chooseAnother: "Choose another file",
  },
  fr: {
    drop: "Déposez un fichier ici",
    oneFile: "Choisissez un seul fichier à la fois.",
    choose: "Choisir un fichier",
    chooseAnother: "Choisir un autre fichier",
  },
});
