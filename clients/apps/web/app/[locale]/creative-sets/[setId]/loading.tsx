import { RowsSkeleton } from '@/components/platform-ui'

export default function Loading() {
  return (
    <div className="p-8">
      <RowsSkeleton label="Loading Story Sets…" />
    </div>
  )
}
