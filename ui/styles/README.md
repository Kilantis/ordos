# Interface styles

`ds.css` loads the shared design system, its aliases for existing application
styles, and `app.css`. Palette, typography and common controls live in
`design-system/`; page-specific styles stay beside their component in `src/pages/`.
Use `--sienna-*` tokens for new styles.

The root `data-theme` attribute selects light or dark. The application owns the
stored preference and uses the system preference when none has been saved.
