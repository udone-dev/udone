import SiteHeader from "./components/SiteHeader.tsx";
import SiteFooter from "./components/SiteFooter.tsx";
import Home from "./pages/Home.tsx";
import Milestones from "./pages/Milestones.tsx";

// The host serves index.html for any path without an extension, so the page is
// chosen from the path on load; links between pages load the page again.
const onMilestones = location.pathname.replace(/\/+$/, "") === "/milestones";

export default function App() {
  return (
    <>
      <a class="skip-link" href="#main">
        Skip to content
      </a>
      <SiteHeader />
      <main id="main" tabindex="-1" class="site-main">
        {onMilestones ? <Milestones /> : <Home />}
      </main>
      <SiteFooter />
    </>
  );
}
