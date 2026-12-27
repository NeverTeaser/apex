interface BrandMarkProps {
  className?: string;
}

/**
 * Frameless Swiss-minimalist stepped kinetic bars mark.
 * Brand-agnostic (works for both Apex and LepMind Cloud Agent) and adapts
 * cleanly via currentColor across light, dark, and obsidian surfaces.
 */
export function BrandMark({ className = 'h-5 w-auto shrink-0' }: BrandMarkProps) {
  return (
    <svg
      viewBox="4 6 24 20"
      fill="none"
      aria-hidden="true"
      className={className}
    >
      <path d="M4 22.5L13.5 6H19.5L10 22.5H4Z" fill="currentColor" />
      <path d="M12.5 26L22 9.5H28L18.5 26H12.5Z" fill="currentColor" />
    </svg>
  );
}
