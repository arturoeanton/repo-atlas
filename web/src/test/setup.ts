import '@testing-library/jest-dom/vitest'
import { configure } from '@testing-library/react'

// Heavy views (ELK layout) can take a few seconds on a loaded CI machine.
configure({ asyncUtilTimeout: 12_000 })
