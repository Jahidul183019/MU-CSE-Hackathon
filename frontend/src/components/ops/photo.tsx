import type { ReactNode } from 'react'
import { motion } from 'motion/react'
import { cn } from '@/lib/utils'

/**
 * Photographs of the Sreemangal tea gardens (Moulvibazar, Sylhet), from Wikimedia Commons.
 * Resized and cropped for the web; each is shown with its author and licence.
 * Full list: public/images/sreemangal/CREDITS.md
 */
export type PhotoKey = 'estatePath' | 'terracesHaze' | 'shadeTrees' | 'teaLeaves' | 'pluckersTerraces' | 'pluckersSlope' | 'leafCollection' | 'leafCollectionBand' | 'pluckerFinlay'

interface Photo {
  src: string
  srcSet: string
  alt: string
  author: string
  license: string
  licenseUrl: string
  page: string
}

const base = '/images/sreemangal'

const SA4 = { license: 'CC BY-SA 4.0', licenseUrl: 'https://creativecommons.org/licenses/by-sa/4.0/' }

export const PHOTOS: Record<PhotoKey, Photo> = {
  pluckerFinlay: {
    src: `${base}/plucker-finlay-1920.webp`,
    srcSet: `${base}/plucker-finlay-1280.webp 1280w, ${base}/plucker-finlay-1920.webp 1920w`,
    alt: 'A woman plucking tea among the bushes of a tea plantation outside Srimangal',
    author: 'Adam Jones',
    license: 'CC BY-SA 2.0',
    licenseUrl: 'https://creativecommons.org/licenses/by-sa/2.0/',
    page: 'https://commons.wikimedia.org/wiki/File:Woman_in_Finlay_Tea_Plantation_-_Outside_Srimangal_-_Sylhet_Division_-_Bangladesh_(12903714215).jpg',
  },
  pluckersTerraces: {
    src: `${base}/pluckers-terraces-1920.webp`,
    srcSet: `${base}/pluckers-terraces-1280.webp 1280w, ${base}/pluckers-terraces-1920.webp 1920w`,
    alt: 'Tea pluckers at work among terraced tea bushes, Sreemangal',
    author: 'Ifsanjry',
    ...SA4,
    page: 'https://commons.wikimedia.org/wiki/File:Tea_gardens_Srimangal_Sreemangal_Upazila_Moulvibazar_Maulvibazar_Moulavibazar_Sylhet_233.jpg',
  },
  pluckersSlope: {
    src: `${base}/pluckers-slope-1920.webp`,
    srcSet: `${base}/pluckers-slope-1280.webp 1280w, ${base}/pluckers-slope-1920.webp 1920w`,
    alt: 'Two tea pluckers working on a sunlit slope of tea bushes',
    author: 'Sufe',
    ...SA4,
    page: 'https://commons.wikimedia.org/wiki/File:Tea_Garden_in_Bangladesh.jpg',
  },
  leafCollection: {
    src: `${base}/leaf-collection-1920.webp`,
    srcSet: `${base}/leaf-collection-1280.webp 1280w, ${base}/leaf-collection-1920.webp 1920w`,
    alt: 'Tea workers bring the day’s plucked leaf to the weighing shed in Srimangal',
    author: 'MohammedSuman22',
    ...SA4,
    page: 'https://commons.wikimedia.org/wiki/File:Life_in_Srimangal%E2%80%99s_Tea_Gardens.jpg',
  },
  leafCollectionBand: {
    src: `${base}/leaf-collection-band-2000.webp`,
    srcSet: `${base}/leaf-collection-band-1200.webp 1200w, ${base}/leaf-collection-band-2000.webp 2000w`,
    alt: 'Tea workers bring the day’s plucked leaf to the weighing shed in Srimangal',
    author: 'MohammedSuman22',
    ...SA4,
    page: 'https://commons.wikimedia.org/wiki/File:Life_in_Srimangal%E2%80%99s_Tea_Gardens.jpg',
  },
  estatePath: {
    src: `${base}/estate-path-1920.webp`,
    srcSet: `${base}/estate-path-1280.webp 1280w, ${base}/estate-path-1920.webp 1920w, ${base}/estate-path-2400.webp 2400w`,
    alt: 'An earth path between rows of tea bushes under tall shade trees in a Sreemangal tea garden',
    author: 'Kritzolina',
    license: 'CC BY-SA 4.0',
    licenseUrl: 'https://creativecommons.org/licenses/by-sa/4.0/',
    page: 'https://commons.wikimedia.org/wiki/File:Tea_gardens_in_Sreemangal_01.jpg',
  },
  terracesHaze: {
    src: `${base}/terraces-haze-2000.webp`,
    srcSet: `${base}/terraces-haze-1200.webp 1200w, ${base}/terraces-haze-2000.webp 2000w`,
    alt: 'Terraced tea bushes and bare shade trees in morning haze, Sreemangal',
    author: 'Ifsanjry',
    license: 'CC BY-SA 4.0',
    licenseUrl: 'https://creativecommons.org/licenses/by-sa/4.0/',
    page: 'https://commons.wikimedia.org/wiki/File:Tea_gardens_Srimangal_Sreemangal_Upazila_Moulvibazar_Maulvibazar_Moulavibazar_Sylhet_05.jpg',
  },
  shadeTrees: {
    src: `${base}/shade-trees-2000.webp`,
    srcSet: `${base}/shade-trees-1200.webp 1200w, ${base}/shade-trees-2000.webp 2000w`,
    alt: 'A slope of tea bushes with a shade tree, Sreemangal',
    author: 'Radman Siddiki',
    license: 'CC BY 4.0',
    licenseUrl: 'https://creativecommons.org/licenses/by/4.0/',
    page: 'https://commons.wikimedia.org/wiki/File:Tea_Gardens_of_Sreemangal_02.jpg',
  },
  teaLeaves: {
    src: `${base}/tea-leaves-2000.webp`,
    srcSet: `${base}/tea-leaves-1200.webp 1200w, ${base}/tea-leaves-2000.webp 1920w`,
    alt: 'Close view of tea leaves on a bush in Sreemangal',
    author: 'Kritzolina',
    license: 'CC BY-SA 4.0',
    licenseUrl: 'https://creativecommons.org/licenses/by-sa/4.0/',
    page: 'https://commons.wikimedia.org/wiki/File:Tea_gardens_in_Sreemangal_08.jpg',
  },
}

export function PhotoCredit({ photo, className }: { photo: PhotoKey; className?: string }) {
  const p = PHOTOS[photo]
  return (
    <span className={cn('text-[11px] leading-none', className)}>
      Photo:{' '}
      <a href={p.page} target="_blank" rel="noreferrer" className="underline decoration-current/40 underline-offset-2 hover:decoration-current">
        {p.author}
      </a>
      , Sreemangal,{' '}
      <a href={p.licenseUrl} target="_blank" rel="noreferrer" className="underline decoration-current/40 underline-offset-2 hover:decoration-current">
        {p.license}
      </a>
    </span>
  )
}

/** Editorial page header with a separate, credited garden photograph. */
export function PhotoBanner({
  photo,
  eyebrow,
  title,
  description,
  actions,
  children,
  position = 'center',
}: {
  photo: PhotoKey
  eyebrow?: ReactNode
  title: ReactNode
  description?: ReactNode
  actions?: ReactNode
  children?: ReactNode
  position?: string
}) {
  const p = PHOTOS[photo]
  return (
    <motion.section initial={{ opacity: 0 }} animate={{ opacity: 1 }} className="mb-7 grid overflow-hidden rounded-2xl border bg-surface-raised md:grid-cols-[minmax(0,1fr)_minmax(16rem,36%)]">
      <div className="flex flex-col justify-center gap-4 px-5 py-6 sm:px-8 sm:py-8">
        <div>
          {eyebrow ? <div className="mb-2 text-sm font-medium text-brand">{eyebrow}</div> : null}
          <h1 className="font-display text-[clamp(2.25rem,4vw,3.5rem)] leading-[1.04] tracking-[-0.035em]">{title}</h1>
          {description ? <p className="mt-2.5 max-w-xl text-sm leading-relaxed text-muted-foreground sm:text-base">{description}</p> : null}
        </div>
        {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
        {children}
      </div>
      <figure className="relative min-h-32 overflow-hidden border-t md:border-t-0 md:border-l">
        <img src={p.src} srcSet={p.srcSet} sizes="(min-width: 768px) 40vw, 100vw" alt={p.alt} className="absolute inset-0 size-full object-cover" style={{ objectPosition: position }} />
        <figcaption className="absolute right-2 bottom-2 max-w-[calc(100%-1rem)] rounded bg-black/75 px-2 py-0.5 text-white">
          <PhotoCredit photo={photo} />
        </figcaption>
      </figure>
    </motion.section>
  )
}
