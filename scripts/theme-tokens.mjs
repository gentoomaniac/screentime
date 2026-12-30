// Prints the Material 3 colour tokens of the web page theme (pkg/server/static/theme.css):
// primary from the seed teal, secondary and tertiary from the blue of the logo.
//
//   npm install @material/material-color-utilities@0.3.0  # in an empty directory
//   cp theme-tokens.mjs there; node theme-tokens.mjs
//
// Paste the two blocks into theme.css. Run it again only to change the seed colours.
import {
  argbFromHex, hexFromArgb, Hct, TonalPalette, DynamicScheme, MaterialDynamicColors as M,
} from '@material/material-color-utilities';

const seed = Hct.fromInt(argbFromHex('#006A6A'));
const logoBlue = Hct.fromInt(argbFromHex('#2F80ED'));

const tokens = {
  primary: M.primary, 'on-primary': M.onPrimary, 'primary-container': M.primaryContainer, 'on-primary-container': M.onPrimaryContainer,
  secondary: M.secondary, 'on-secondary': M.onSecondary, 'secondary-container': M.secondaryContainer, 'on-secondary-container': M.onSecondaryContainer,
  tertiary: M.tertiary, 'on-tertiary': M.onTertiary, 'tertiary-container': M.tertiaryContainer, 'on-tertiary-container': M.onTertiaryContainer,
  error: M.error, 'on-error': M.onError, 'error-container': M.errorContainer, 'on-error-container': M.onErrorContainer,
  background: M.background, 'on-background': M.onBackground,
  surface: M.surface, 'on-surface': M.onSurface, 'surface-variant': M.surfaceVariant, 'on-surface-variant': M.onSurfaceVariant,
  outline: M.outline, 'outline-variant': M.outlineVariant, shadow: M.shadow, scrim: M.scrim,
  'inverse-surface': M.inverseSurface, 'inverse-on-surface': M.inverseOnSurface, 'inverse-primary': M.inversePrimary,
  'surface-dim': M.surfaceDim, 'surface-bright': M.surfaceBright,
  'surface-container-lowest': M.surfaceContainerLowest, 'surface-container-low': M.surfaceContainerLow,
  'surface-container': M.surfaceContainer, 'surface-container-high': M.surfaceContainerHigh,
  'surface-container-highest': M.surfaceContainerHighest,
};

for (const isDark of [false, true]) {
  const scheme = new DynamicScheme({
    sourceColorArgb: argbFromHex("#006A6A"),
    variant: 2, // TONAL_SPOT
    contrastLevel: 0,
    isDark,
    primaryPalette: TonalPalette.fromHueAndChroma(seed.hue, 48),
    secondaryPalette: TonalPalette.fromHueAndChroma(logoBlue.hue, 24),
    tertiaryPalette: TonalPalette.fromHueAndChroma(logoBlue.hue, 36),
    neutralPalette: TonalPalette.fromHueAndChroma(seed.hue, 6),
    neutralVariantPalette: TonalPalette.fromHueAndChroma(seed.hue, 8),
  });
  console.log(isDark ? '/* dark */' : '/* light */');
  for (const [name, color] of Object.entries(tokens)) {
    console.log(`  --${name}: ${hexFromArgb(color.getArgb(scheme))};`);
  }
}
