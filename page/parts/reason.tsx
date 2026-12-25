// Why a customer is unhappy. Names from the code stand between backticks.
export function Reason({ text }: { text: string }) {
  return text.split("`").map((part, i) => (i % 2 ? <code key={i}>{part}</code> : part));
}
