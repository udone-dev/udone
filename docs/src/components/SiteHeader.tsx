import logo from "@udone-dev/brand/logo.svg";

export default function SiteHeader() {
  return (
    <header class="site-header">
      <nav class="site-nav" aria-label="Site">
        <a class="site-logo" href="/">
          <img class="site-logo-image" src={logo} alt="udone" width="1196" height="484" />
          <span class="site-logo-sub">docs</span>
        </a>
        <ul class="site-nav-links">
          <li>
            <a href="https://udone.dev/">udone.dev</a>
          </li>
          <li>
            <a href="https://play.udone.dev/">Playground</a>
          </li>
          <li>
            <a href="https://github.com/udone-dev/udone">GitHub</a>
          </li>
        </ul>
      </nav>
    </header>
  );
}
