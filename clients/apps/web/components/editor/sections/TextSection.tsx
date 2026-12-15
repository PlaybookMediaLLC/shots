'use client';

import * as React from 'react';
import { PlusIcon as Add01Icon } from '@phosphor-icons/react/dist/ssr/Plus';
import { Button } from '@/components/ui/button';
import { useImageStore } from '@/lib/store';
import { useEditorPanels } from '@/lib/store/editor-panels';
import { SectionWrapper } from './SectionWrapper';
import { TextLayerList } from '@/components/text-overlay/text-overlay-controls';

export function TextSection({ defaultOpen = false }: { defaultOpen?: boolean } = {}) {
  const addTextOverlay = useImageStore((state) => state.addTextOverlay);
  const setSelectedTextId = useImageStore((state) => state.setSelectedTextId);

  const handleAddText = () => {
    setSelectedTextId(addTextOverlay());
    useEditorPanels.getState().showTab('edit');
  };

  return (
    <SectionWrapper
      title="Text"
      defaultOpen={defaultOpen}
      action={
        <Button
          variant="custom"
          size={null}
          type="button"
          aria-label="Add Text"
          onClick={handleAddText}
          className="flex h-8 items-center gap-1 rounded-md bg-muted/60 px-2 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <Add01Icon size={12} />
          <span>Add</span>
        </Button>
      }
    >
      <TextLayerList />
    </SectionWrapper>
  );
}
