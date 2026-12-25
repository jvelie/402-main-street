import { codeToHtml } from "shiki";
import { Copy } from "./copy";

const LANGUAGES: Record<string, string> = {
  js: "js",
  mjs: "js",
  ts: "ts",
  json: "json",
  py: "python",
  go: "go",
  mod: "text",
  rb: "ruby",
  php: "php",
  cs: "csharp",
  rs: "rust",
  toml: "toml",
  exs: "elixir",
  ex: "elixir",
  java: "java",
  xml: "xml",
};

export async function Code({ name, text }: { name: string; text: string }) {
  const lang = name === "Gemfile" ? "ruby" : (LANGUAGES[name.split(".").at(-1) ?? ""] ?? "text");
  const html = await codeToHtml(text.trimEnd(), {
    lang,
    themes: { light: "github-light", dark: "github-dark-default" },
    defaultColor: "light-dark()",
    // The keyboard can already stop there, to scroll. This tells people where they are.
    transformers: [{ pre: ({ properties }) => void Object.assign(properties, { role: "region", ariaLabel: name }) }],
  });
  return (
    <figure className="code">
      <figcaption>
        <code>{name}</code>
        <Copy text={text} />
      </figcaption>
      <div dangerouslySetInnerHTML={{ __html: html }} />
    </figure>
  );
}
