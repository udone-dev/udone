import CopyButton from "../../components/CopyButton.tsx";

const prompt = "Set up a new app with https://udone.dev";

// AgentPrompt is the instructions to paste into a coding agent, with a button
// that copies them.
export default function AgentPrompt() {
  return (
    <div class="start">
      <h2 class="start-title">Let your agent do it</h2>
      <div class="start-box">
        <div class="start-bar">
          <p>Paste this into any coding agent.</p>
        </div>
        <div class="start-code">
          <pre class="agent-prompt">
            <code>{prompt}</code>
          </pre>
          <CopyButton text={prompt} />
        </div>
      </div>
    </div>
  );
}
