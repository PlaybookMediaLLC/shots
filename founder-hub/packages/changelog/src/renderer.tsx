import { Streamdown } from "streamdown";

import { changelogComponents } from "./components";

export interface ChangelogContentProps {
  content: string;
  components?: Record<string, React.ComponentType<any>>;
  icons?: React.ComponentProps<typeof Streamdown>["icons"];
  className?: string;
}

export function ChangelogContent({
  content,
  components,
  icons,
  className,
}: ChangelogContentProps) {
  const merged = components
    ? { ...changelogComponents, ...components }
    : changelogComponents;

  return (
    <Streamdown
      className={className}
      components={merged}
      icons={icons}
      allowedTags={{ banner: ["title", "variant"] }}
      isAnimating={false}
      linkSafety={{ enabled: false }}
    >
      {content}
    </Streamdown>
  );
}
