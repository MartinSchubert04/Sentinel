<script lang="ts">
  // Logo de Sentinel (docs/brand/mark.svg): disco grafito, ojo crema con el párpado de arriba
  // plano e inclinado, mirando de reojo con la pupila menta. Colores fijos: no sigue al tema.
  // El id del clipPath es único por instancia para poder repetir el logo en la página.
  let { size = 28 }: { size?: number } = $props();
  const uid = $props.id();
  const clip = `sentinel-eye-${uid}`;
  const lid = "M5 28.5 L59 32 C52 45.5 42 50.5 32 50.5 C22 50.5 12 44 5 28.5Z";
</script>

<svg width={size} height={size} viewBox="0 0 64 64" aria-hidden="true">
  <defs><clipPath id={clip}><path d={lid} /></clipPath></defs>
  <circle cx="32" cy="32" r="30" fill="#2a2d33" />
  <path d={lid} fill="#ece6d6" />
  <g clip-path="url(#{clip})">
    <circle cx="40.5" cy="34" r="10.5" fill="#121317" />
    <circle cx="41.3" cy="35.6" r="5" fill="#6ee7b7" />
    <circle cx="44.9" cy="34.4" r="1.8" fill="#ece6d6" />
  </g>
</svg>
