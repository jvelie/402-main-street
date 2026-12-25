"use client";

import { useState } from "react";

export function Copy({ text }: { text: string }) {
  const [label, setLabel] = useState("Copy");
  return (
    <button
      type="button"
      className="copy"
      onClick={async () => {
        const copied = await navigator.clipboard.writeText(text).then(
          () => true,
          () => false, // the browser didn't allow it
        );
        setLabel(copied ? "Copied" : "Can\u2019t copy");
        setTimeout(() => setLabel("Copy"), 2000);
      }}
    >
      <span aria-live="polite">{label}</span>
    </button>
  );
}
