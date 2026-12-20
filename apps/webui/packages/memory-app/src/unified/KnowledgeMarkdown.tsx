import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

// Knowledge is untrusted text. Never execute embedded HTML or fetch remote images.
export default function KnowledgeMarkdown({ text }: { text: string }) {
  return (
    <article className="kb-prose">
      <Markdown
        skipHtml
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ href, children }) =>
            href && /^https?:\/\//i.test(href) ? (
              <a href={href} target="_blank" rel="noreferrer">
                {children}
              </a>
            ) : (
              <span>{children}</span>
            ),
          img: ({ alt }) => <span>{alt}</span>,
          table: ({ children }) => (
            <div className="kb-table">
              <table>{children}</table>
            </div>
          ),
        }}
      >
        {text}
      </Markdown>
    </article>
  );
}
