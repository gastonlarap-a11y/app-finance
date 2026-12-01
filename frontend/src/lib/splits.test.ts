import { describe, expect, it } from 'vitest'
import { formatCLP } from '@/lib/format'
import { fitParts, largestPart, splitGap, splitProblem, splitText, withFirstAbsorbing } from './splits'

const parts = (...p: [string, string][]) => p.map(([category, amount]) => ({ category, amount }))

describe('splitGap', () => {
  it('is what is left to share out; an empty amount counts as 0', () => {
    expect(splitGap('10000', parts(['Comida', '6000'], ['Farmacia', '']))).toBe('4000')
    expect(splitGap('10000', parts(['Comida', '6000'], ['Farmacia', '5000']))).toBe('-1000')
  })
})

describe('splitProblem', () => {
  it.each([
    ['fewer than 2 parts', parts(['Comida', '10000']), 'Divide el gasto en al menos 2 partes.'],
    ['a part without category', parts(['Comida', '6000'], [' ', '4000']), 'Elige la categoría de cada parte.'],
    ['the same category twice', parts(['Comida', '6000'], ['comida', '4000']), '«comida» está dos veces: usa una parte por categoría.'],
    ['an empty amount', parts(['Comida', '10000'], ['Farmacia', '']), 'Cada parte necesita un monto mayor a $0.'],
    [
      'parts that do not add up',
      parts(['Comida', '6000'], ['Farmacia', '3000']),
      `Las partes suman ${formatCLP('9000')} y el gasto es de ${formatCLP('10000')}.`,
    ],
  ])('%s', (_name, p, want) => {
    expect(splitProblem('10000', p)).toBe(want)
  })

  it('accepts parts that add up to the total', () => {
    expect(splitProblem('10000', parts(['Comida', '6000'], ['Farmacia', '4000']))).toBeNull()
  })

  it('refuses more than 10 parts', () => {
    const many = parts(...Array.from({ length: 11 }, (_, i): [string, string] => [`c${i}`, '1']))
    expect(splitProblem('11', many)).toBe('Divide el gasto en hasta 10 partes.')
  })
})

describe('largestPart', () => {
  it('is the biggest amount, the first one on a tie', () => {
    expect(largestPart(parts(['Comida', '4000'], ['Hogar', '6000']))?.category).toBe('Hogar')
    expect(largestPart(parts(['Comida', '5000'], ['Hogar', '5000']))?.category).toBe('Comida')
    expect(largestPart([])).toBeUndefined()
  })
})

describe('withFirstAbsorbing', () => {
  it('gives the first part what the others leave', () => {
    expect(withFirstAbsorbing(parts(['Comida', '10000'], ['Farmacia', '4000']), '10000')).toEqual(parts(['Comida', '6000'], ['Farmacia', '4000']))
    expect(withFirstAbsorbing(parts(['Comida', '10000'], ['Farmacia', ''], ['Hogar', '1500']), '10000')).toEqual(
      parts(['Comida', '8500'], ['Farmacia', ''], ['Hogar', '1500']),
    )
  })

  it('leaves the parts alone when the others already take it all', () => {
    const over = parts(['Comida', '3000'], ['Farmacia', '12000'])
    expect(withFirstAbsorbing(over, '10000')).toEqual(over)
    expect(withFirstAbsorbing(over, '')).toEqual(over)
  })
})

describe('fitParts', () => {
  it('keeps parts that already add up', () => {
    const p = parts(['Comida', '6000'], ['Farmacia', '4000'])
    expect(fitParts(p, '10000')).toEqual(p)
  })

  it('scales stored weights to a changed total, the last part taking the remainder', () => {
    expect(fitParts(parts(['Comida', '6000'], ['Farmacia', '4000']), '10200')).toEqual(parts(['Comida', '6120'], ['Farmacia', '4080']))
    expect(fitParts(parts(['A', '1'], ['B', '1'], ['C', '1']), '100')).toEqual(parts(['A', '33'], ['B', '33'], ['C', '34']))
  })
})

describe('splitText', () => {
  it('names each category with its amount', () => {
    expect(splitText(parts(['Comida', '6000'], ['Farmacia', '4000']))).toBe(`Comida ${formatCLP('6000')} · Farmacia ${formatCLP('4000')}`)
  })
})
