import type { JSX } from "@solidjs/web";

// ButtonLink is a link drawn as a button: primary for the one action a
// section asks for, ghost for the others.
export default function ButtonLink(
  props: { href: string; variant: "primary" | "ghost"; children: JSX.Element },
) {
  return (
    <a class={`btn btn-${props.variant}`} href={props.href}>
      {props.children}
    </a>
  );
}
