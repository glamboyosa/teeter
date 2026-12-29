import type { ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { Wordmark } from '@/components/wordmark'
import { useCopy } from '@/use-copy'
import { Game } from './game'
import { agentPrompt, install, repo } from './links'

const link =
  'inline-flex min-h-11 items-center font-semibold underline decoration-ink/40 underline-offset-4 hover:decoration-ink'

export const Page = () => (
  <div className="mx-auto max-w-[92rem] px-5 sm:px-8">
    <header className="flex min-h-20 items-center justify-between gap-4 py-4">
      <Wordmark />
      <nav className="flex gap-5 sm:gap-8">
        <a href="#use" className={link}>
          How to use it
        </a>
        <a href={repo} className={link}>
          GitHub
        </a>
      </nav>
    </header>

    <main>
      <h1 className="display text-[clamp(2.75rem,8vw,7.5rem)] [font-stretch:75%]">
        <span className="block">Your tests passed.</span>{' '}
        <span className="block">What did they miss?</span>
      </h1>
      <div className="mt-8 mb-14 grid gap-8 sm:mb-20 lg:grid-cols-2 lg:gap-16">
        <p className="max-w-[40ch] text-xl leading-snug sm:text-2xl">
          Your agent writes more code than you can check by hand. Teeter shows
          you which parts no test protects, by deleting each one and running
          your tests.
        </p>
        <Install />
      </div>
      <Game />

      <Section title="A green tick isn’t proof">
        <div className="grid gap-5 text-lg">
          <p>
            <strong>Find the crash nobody tested.</strong> Every test passed on
            the change above. Yet 15 of its 27 pieces can each be deleted and
            nothing fails. One of them is all that stops a crash when you open
            an empty folder and press the right arrow.
          </p>
          <p>
            <strong>Catch what coverage misses.</strong> A coverage report marks
            9 of those 15 as fully covered. Coverage says a test ran the line.
            Teeter says a test would notice if it was gone.
          </p>
          <p>
            <strong>Hold your agent to it.</strong> “I added tests” becomes
            something you can check. Teeter deletes the code again, and a test
            has to fail.
          </p>
        </div>
      </Section>

      <Section id="use" title="How to use it">
        <video
          controls
          muted
          playsInline
          preload="none"
          poster="/og.png"
          width={1200}
          height={630}
          aria-label="A tower of code blocks. Teeter pulls each one, finds the loose ones, and a new test puts one back."
          className="h-auto w-full rounded-block border-2 border-ink"
        >
          <source src="/teeter.mp4" type="video/mp4" />
        </video>
      </Section>
      <ol className="mt-14 grid gap-14">
        <Step
          title="1. Run it when your agent says it’s done"
          text={
            <>
              Teeter works in a temporary copy, so your files stay as they are.
              It checks your branch and uncommitted work, or any commit you
              name.
            </>
          }
        >
          <Terminal>{`$ teeter
157ee37 Refresh TUI document total after import

1 of 4 pieces are loose. No test fails without them.

internal/tui/model.go
  ▀ line 90
    +     m.refreshingAfterImport = false`}</Terminal>
        </Step>
        <Step
          title="2. Decide about each loose piece"
          text={
            <>
              <code className="font-mono text-base">teeter open</code> shows
              your change as a tower. Click an orange block, then ask for a
              test, take the code out, or say it’s fine.
            </>
          }
        >
          <picture>
            <source
              media="(prefers-color-scheme: dark)"
              srcSet="/app-dark.png"
            />
            <img
              src="/app.png"
              width={1440}
              height={900}
              loading="lazy"
              alt="The Teeter app. Orange blocks lean out of a tower, and one is open with its code and three choices."
              className="h-auto w-full rounded-block border-2 border-ink"
            />
          </picture>
        </Step>
        <Step
          title="3. Let your agent write the test"
          text={
            <>
              Run{' '}
              <code className="font-mono text-base">teeter connect claude</code>{' '}
              once, or name codex or opencode. In a new session, say “write the
              tests I asked for in Teeter”. Your agent can’t mark its own work:
              a request is covered only when Teeter takes the piece out again
              and a test fails.
            </>
          }
        >
          <figure className="min-w-0">
            <Terminal>{`WRITE A TEST for internal/tui/model.go:251
+  m.browserLoading = true
The person says: Pressing the key twice while the
folder is still loading must not start a second read.

COVERED internal/tui/model.go:251,
by TestAddDoesNotRepeatPendingDirectoryRead,
TestAddOpensInTerminalFileBrowser`}</Terminal>
            <figcaption className="mt-3 text-muted">
              From a real run. Codex wrote two tests in 86 seconds.
            </figcaption>
          </figure>
        </Step>
        <Step
          title="4. Make it automatic"
          text={
            <>
              Run{' '}
              <code className="font-mono text-base">teeter watch claude</code>{' '}
              and it checks each time your agent says it’s done. It can also
              comment on pull requests.{' '}
              <a
                href={`${repo}#when-your-agent-says-its-done`}
                className={link}
              >
                Set it up
              </a>
            </>
          }
        >
          <figure className="min-w-0">
            <Terminal>{`CODEX   All tests passed. Only cart.js changed.

TEETER  Every test still passes without
        your change to cart.js.

CODEX   The existing suite covers neither
        negative quantities nor rounding.`}</Terminal>
            <figcaption className="mt-3 text-muted">
              From a real run. Codex’s words are quoted, and Teeter’s are
              shortened.
            </figcaption>
          </figure>
        </Step>
      </ol>

      <p className="mt-20 max-w-[60ch] text-lg text-muted">
        Teeter finds code nobody is checking. Whether that code is right is
        still your call, and some of it, like wording and logging, is fine
        without a test.
      </p>
    </main>

    <footer className="mt-28 flex flex-wrap items-center justify-between gap-x-8 gap-y-2 border-t-2 border-ink py-8 text-muted">
      <p>MIT licence. The tower above is a real change from Docket.</p>
      <div className="flex flex-wrap gap-x-8">
        <a href={`${repo}/releases`} className={link}>
          Downloads
        </a>
        <a href="/llms.txt" className={link}>
          llms.txt
        </a>
        <a href={`${repo}#how-it-compares`} className={link}>
          How it compares
        </a>
      </div>
    </footer>
  </div>
)

const Install = () => {
  const command = useCopy(install, 'Copy')
  const prompt = useCopy(agentPrompt, 'Copy a prompt for your agent')
  return (
    <div className="min-w-0">
      <div className="flex flex-col gap-1 rounded-block bg-ink p-1 text-paper sm:flex-row sm:items-center">
        <code
          tabIndex={0}
          role="region"
          aria-label="Install command"
          className="min-w-0 flex-1 overflow-x-auto px-4 py-3 font-mono text-[0.8125rem] whitespace-nowrap"
        >
          {install}
        </code>
        <Button className="bg-paper text-ink" onClick={command.copy}>
          <span aria-live="polite">{command.label}</span>
        </Button>
      </div>
      <Button variant="outline" className="mt-3" onClick={prompt.copy}>
        <span aria-live="polite">{prompt.label}</span>
      </Button>
      <p className="mt-3 text-muted">macOS and Linux. No account or key.</p>
    </div>
  )
}

const Section = ({
  id,
  title,
  children,
}: {
  id?: string
  title: string
  children: ReactNode
}) => (
  <section
    id={id}
    className="mt-28 grid gap-8 border-t-2 border-ink pt-10 lg:grid-cols-2 lg:gap-16"
  >
    <h2 className="max-w-[14ch] display text-[clamp(2.25rem,5vw,4.25rem)] text-balance [font-stretch:75%]">
      {title}
    </h2>
    {children}
  </section>
)

const Step = ({
  title,
  text,
  children,
}: {
  title: string
  text: ReactNode
  children: ReactNode
}) => (
  <li className="grid gap-6 lg:grid-cols-2 lg:gap-16">
    <div>
      <h3 className="mb-3 display text-3xl text-balance [font-stretch:75%] sm:text-4xl">
        {title}
      </h3>
      <p className="max-w-[52ch] text-lg">{text}</p>
    </div>
    <div className="min-w-0">{children}</div>
  </li>
)

const Terminal = ({ children }: { children: string }) => (
  <pre
    tabIndex={0}
    className="overflow-x-auto rounded-block bg-ink p-5 font-mono text-[0.8125rem] leading-6 text-paper"
  >
    {children}
  </pre>
)
