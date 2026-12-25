import "@fontsource/barlow/400.css";
import "@fontsource/barlow/600.css";
import "@fontsource/barlow-condensed/600.css";
import "@fontsource/barlow-condensed/700.css";
import "./style.css";
import type { Metadata } from "next";
import Link from "next/link";
import type { ReactNode } from "react";
import { REPO } from "../street";

export const metadata: Metadata = {
  metadataBase: new URL("https://jvelie.github.io"),
  title: { default: "402 Main Street", template: "%s | 402 Main Street" },
  description: "The same one-cent shop in every web framework, paid with x402. Copy the one for yours.",
};

export default function Layout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body>
        <noscript>
          <style>{".copy { display: none }"}</style>
        </noscript>
        <header>
          <Link href="/" className="sign">
            <small>402</small> Main Street
          </Link>
          <nav>
            <Link href="/#customers">Customers</Link>
            <Link href="/#open">Open a shop</Link>
            <a href={REPO}>GitHub</a>
          </nav>
        </header>
        {children}
        <footer>
          <p>
            The shops, the x402 packages and the bank&rsquo;s checks are real code. Only the money is pretend, so nobody
            needs an account, a key or a cent. Copy any shop you like, you don&rsquo;t have to mention us.
          </p>
          <p>
            402 Main Street isn&rsquo;t run by the <a href="https://www.x402.org">x402 project</a>.
          </p>
        </footer>
      </body>
    </html>
  );
}
