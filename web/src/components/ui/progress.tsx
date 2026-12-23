type Props = { label: string; value: number; max: number }

export function ProgressBar({ label, value, max }: Props) {
  const percent = max > 0 ? Math.max(0, Math.min(100, 100 * value / max)) : 0
  return <div className="progress" role="progressbar" aria-label={label} aria-valuenow={Math.round(percent)}>
    <div className="progress-bar" style={{ width: percent + '%' }} />
  </div>
}
