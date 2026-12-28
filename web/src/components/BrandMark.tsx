interface BrandMarkProps {
  className?: string;
}

/**
 * Frameless single-color cloud silhouette with a negative-space robot head.
 * Adapts via currentColor across light, dark, and obsidian surfaces.
 */
export function BrandMark({ className = 'h-5 w-auto shrink-0' }: BrandMarkProps) {
  return (
    <svg
      viewBox="1 3 22 17.5"
      fill="none"
      aria-hidden="true"
      className={className}
    >
      <path
        fill="currentColor"
        fillRule="evenodd"
        d="M6.8 19.6C3.9 19.6 1.7 17.4 1.7 14.5C1.7 12.0 3.5 9.9 5.9 9.5C6.7 6.3 9.5 4.0 12.9 4.0C16.7 4.0 19.8 7.0 20.0 10.7C21.5 11.4 22.5 13.0 22.5 14.8C22.5 17.5 20.3 19.6 17.6 19.6H17.4V13.4C17.4 12.2 16.5 11.3 15.3 11.3H12.95V9.5C13.3 9.3 13.5 8.9 13.5 8.45C13.5 7.8 12.95 7.3 12.3 7.3C11.65 7.3 11.1 7.8 11.1 8.45C11.1 8.9 11.3 9.3 11.65 9.5V11.3H9.3C8.1 11.3 7.2 12.2 7.2 13.4V19.6H6.8Z"
      />
      <circle cx="10.25" cy="15.35" r="1.25" fill="currentColor" />
      <circle cx="14.35" cy="15.35" r="1.25" fill="currentColor" />
    </svg>
  );
}
