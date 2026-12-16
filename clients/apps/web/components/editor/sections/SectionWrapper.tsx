'use client';

import * as React from 'react';
import { ArrowDownIcon as ArrowDown01Icon } from '@phosphor-icons/react/dist/ssr/ArrowDown';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button'

interface SectionWrapperProps {
  title: string;
  badge?: string;
  children: React.ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  action?: React.ReactNode;
}

export function SectionWrapper({
  title,
  badge,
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
      <div className="w-full px-2 group">
        <div className="flex items-center justify-between gap-1.5">
          <Button variant="custom" size={null}
            type="button"
            onClick={toggle}
            aria-expanded={isOpen}
            aria-controls={contentId}
            className="flex min-h-11 items-center gap-1.5 flex-1 min-w-0 py-3 text-left"
          >
            <ArrowDown01Icon
              size={16}
              className={cn(
                'shrink-0 text-muted-foreground transition-transform duration-200',
                !isOpen && '-rotate-90'
              )}
            />
            <span className="truncate text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground group-hover:text-foreground">
              {title}
            </span>
          </Button>
          {action && <div className="shrink-0">{action}</div>}
        </div>
        {badge ? (
          <div className="-mt-2 pb-2 pl-[1.375rem]">
            <span className="inline-flex rounded-md border border-foreground/10 bg-foreground/[0.04] px-1.5 py-0.5 text-[0.625rem] font-medium text-muted-foreground">
              {badge}
            </span>
          </div>
        ) : null}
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
