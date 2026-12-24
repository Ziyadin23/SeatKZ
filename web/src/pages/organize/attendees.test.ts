import { describe, expect, it } from 'vitest'
import type { Attendee } from '../../api/client'
import { matching } from './attendees'

const person = (name: string, telegramUsername: string | null = null) =>
  ({ name, telegramUsername }) as Attendee

const found = (list: Attendee[], search: string) => matching(list, search).map((p) => p.name)

describe('finding a person by what was typed', () => {
  it.each([
    ['Алёна', 'алена'],
    ['Семён', 'СЕМЕН'],
    ['Семен', 'семён'],
    ['Әсел', 'асел'],
    ['Ғабит', 'габит'],
    ['Қайрат', 'кайрат'],
    ['Жаң', 'жан'],
    ['Өтеген', 'отеген'],
    ['Ұлдана', 'улдана'],
    ['Үміт', 'умит'],
    ['Шаһизада', 'шахизада'],
    ['Іңкәр', 'инкар'],
    ['ӘУЕЗОВ', 'әуезов'],
    ['Инкар', 'іңкәр'],
  ])('finds %s by "%s"', (name, typed) => {
    expect(found([person(name), person('Dana')], typed)).toEqual([name])
  })

  const list = [person('Aidana Serik', 'aidana_s'), person('Dana Lee', 'dlee'), person('Мария Ким')]

  it.each(['Serik Aidana', '  ser   aid ', 'aidana_s serik', '@aidana', 'Serik @aidana_s'])(
    'takes the words of "%s" in any order, from the name or the username',
    (typed) => {
      expect(found(list, typed)).toEqual(['Aidana Serik'])
    },
  )

  it('wants every word', () => {
    expect(found(list, 'aidana lee')).toEqual([])
  })

  it.each(['', '   ', '@'])('shows everyone for "%s"', (typed) => {
    expect(matching(list, typed)).toEqual(list)
  })
})
