'use client';

import * as React from 'react';
import { ArrowDownIcon as ArrowDown01Icon } from '@phosphor-icons/react/dist/ssr/ArrowDown';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button'

interface SectionWrapperProps {
  title: string;
  children: React.ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  action?: React.ReactNode;
}

export function SectionWrapper({
  title,
  children,
  defaultOpen = false,
  open,
  onOpenChange,
  className,
  action
}: SectionWrapperProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = React.useState(defaultOpen);
  const isOpen = open ?? uncontrolledOpen;
  const toggle = () => {
    const next = !isOpen;
    if (open === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };
  const contentId = React.useId();

  return (
    <div className={cn('mb-1', className)}>
      <div
        className="w-full flex items-center justify-between gap-2 px-2 group"
      >
        <Button variant="custom" size={null}
          type="button"
          onClick={toggle}
          aria-expanded={isOpen}
          aria-controls={contentId}
          className="flex min-h-11 items-center gap-2 flex-1 py-3 text-left"
        >
          <ArrowDown01Icon
            size={16}
            className={cn(
              'text-muted-foreground transition-transform duration-200',
              !isOpen && '-rotate-90'
            )}
          />
          <span className="text-xs font-semibold uppercase tracking-wider text-muted-foreground group-hover:text-foreground">
            {title}
          </span>
        </Button>
        {action && <div>{action}</div>}
      </div>

      <div id={contentId} hidden={!isOpen}>
        {isOpen ? (
          <div className="px-2 pb-4 space-y-4">
            {children}
          </div>
        ) : null}
      </div>
    </div>
  );
}
