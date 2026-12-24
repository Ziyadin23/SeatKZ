/* Believable data for working without the API. Times are relative to today. */
import { fromWallTime, toWallTime, zoneToCalculateWith } from '../lib/time'
import type { MockEvent, MockRegistration, MockState, MockUser } from './backend'

export const ZONE = 'Asia/Almaty'
export const UTC_OFFSET_MINUTES = 300
/** The ticket of the demo person for the song evening, to try the door with. */
export const DEMO_TICKET = '7e57c0de-0000-4000-8000-000000000001'

export const uuid = (kind: string, n: number) =>
  `${kind}-0000-4000-8000-${n.toString(16).padStart(12, '0')}`
export const ids = {
  user: (n: number) => uuid('0a0a0a0a', n),
  club: (n: number) => uuid('c1c1c1c1', n),
  event: (n: number) => uuid('e0e0e0e0', n),
  registration: (n: number) => uuid('4e4e4e4e', n),
  ticket: (n: number) => uuid('7e57c0de', n),
}

const FIRST = [
  'Айгерім',
  'Нұрлан',
  'Гүлшат',
  'Мақсат',
  'Шыңғыс',
  'Томирис',
  'Ерасыл',
  'Әсел',
  'Ұлдана',
  'Қайрат',
  'Дмитрий',
  'Алина',
  'Тимур',
  'Мария',
  'Daniyar',
  'Sofia',
  'Arman',
  'Kamila',
  'Alex',
  'Dana',
  'Madi',
  'Aruzhan',
  'Ilyas',
  'Zarina',
]
const LAST = [
  'Сейітқали',
  'Әбдіғаппаров',
  'Өтеуова',
  'Жұмабаев',
  'Қайратұлы',
  'Аманжол',
  'Ержанұлы',
  'Ковалёв',
  'Петрова',
  'Lee',
  'Kim',
  'Ospanov',
  'Nurzhanova',
  'Ahmetov',
  'Иванова',
  'Бекенов',
  'Tulegen',
  'Sadykova',
  'Орынбасар',
]

export function seed(now = new Date()): MockState {
  // This stands in for the server but runs in the browser, whose zone data may be old.
  const zone = zoneToCalculateWith(ZONE, UTC_OFFSET_MINUTES, now.getTime())
  const today = toWallTime(now.toISOString(), zone).slice(0, 10)
  const at = (days: number, time: string) => {
    const date = new Date(`${today}T00:00:00Z`)
    date.setUTCDate(date.getUTCDate() + days)
    return fromWallTime(`${date.toISOString().slice(0, 10)}T${time}`, zone)!
  }
  // Tonight, unless it is already too late for that.
  const tonight =
    Date.parse(at(0, '19:00')) > now.getTime() + 3_600_000 ? at(0, '19:00') : at(1, '17:00')

  const users: MockUser[] = [
    { id: ids.user(1), name: 'Aidana Serik', username: 'aidana' },
    { id: ids.user(2), name: 'Нұрлан Әбдіғаппаров', username: 'nurlan_a' },
  ]
  for (let i = 0; i < 1000; i++) {
    const first = FIRST[i % FIRST.length]!
    const last = LAST[(i * 7 + Math.floor(i / FIRST.length)) % LAST.length]!
    users.push({
      id: ids.user(i + 10),
      name: `${first} ${last}`,
      // Not everyone on Telegram has a username.
      username: i % 4 === 3 ? null : `student${i + 10}`,
    })
  }

  const events: MockEvent[] = []
  const registrations: MockRegistration[] = []
  let registered = 0

  type Plan = Omit<MockEvent, 'id' | 'cancelled' | 'description'> & {
    description?: string
    cancelled?: boolean
    taken?: number
    waiting?: number
    came?: number
    /** Where the demo person stands. */
    me?: 'seat' | number
    myArrival?: boolean
  }

  function add(n: number, plan: Plan) {
    const { taken = 0, waiting = 0, came = 0, me, myArrival, cancelled = false, ...event } = plan
    const id = ids.event(n)
    events.push({ description: '', ...event, id, cancelled })
    const registeredAt = new Date(now.getTime() - 3 * 86_400_000).toISOString()
    for (let i = 0; i < taken + waiting; i++) {
      const waitlisted = i >= taken
      const mine = me === 'seat' ? i === 0 : typeof me === 'number' && i === taken + me - 1
      const user = mine ? users[0]! : users[2 + ((i + n * 37) % 1000)]!
      registered++
      const checkedIn = mine ? myArrival === true : !waitlisted && i > 0 && i <= came
      registrations.push({
        id: ids.registration(registered),
        eventId: id,
        userId: user.id,
        status: waitlisted ? 'waitlisted' : 'confirmed',
        queue: registered,
        ticketCode: n === 3 && mine ? DEMO_TICKET : ids.ticket(registered + 1),
        registeredAt,
        checkedInAt: checkedIn
          ? new Date(Math.min(now.getTime(), Date.parse(event.startsAt)) - i * 20_000).toISOString()
          : null,
      })
    }
  }

  add(1, {
    clubId: ids.club(1),
    title: 'Debate night: should attendance be compulsory?',
    description:
      'Two teams, one motion, and the room decides.\n\nCome to speak or only to listen. No experience needed, and we explain the format before we start.',
    location: 'Room 305, main building',
    startsAt: tonight,
    capacity: 40,
    taken: 31,
  })
  add(2, {
    clubId: ids.club(3),
    title: 'Кофе и код: первая встреча для новичков',
    description:
      'Пишем первую программу вместе и пьём кофе.\n\nНоутбук желателен. Если его нет, сядете в пару с тем, у кого есть.',
    location: 'Библиотека, 2 этаж, зал 4',
    startsAt: at(1, '18:00'),
    capacity: 30,
    taken: 30,
    waiting: 7,
    me: 3,
  })
  add(3, {
    clubId: ids.club(2),
    title: 'Қысқы ән кеші: өлең оқимыз, ұлттық әуендерді бірге үйренеміз',
    description:
      'Домбыра, ән және ыстық шай. Әуенді білмесеңіз де келіңіз, бірге үйренеміз.\n\nЕсікте QR кодыңызды көрсетіңіз.',
    location: 'Студенттер үйі, кіші зал',
    startsAt: at(1, '19:30'),
    capacity: 100,
    taken: 88,
    me: 'seat',
  })
  add(4, {
    clubId: ids.club(5),
    title:
      'International student research showcase and networking evening with lightning talks, posters and an open discussion',
    description: 'Twelve short talks, a poster wall and time to meet the people behind them.',
    location: 'Auditorium B, Science and Innovation Building',
    startsAt: at(3, '17:00'),
    capacity: 120,
    taken: 34,
  })
  add(5, {
    clubId: ids.club(4),
    title: 'One-to-one portfolio review',
    description: 'Twenty minutes with a working photographer. Bring ten pictures.',
    location: 'Photo lab, room 12',
    startsAt: at(3, '19:00'),
    capacity: 1,
  })
  add(6, {
    clubId: ids.club(2),
    title: 'Winter concert for the whole university',
    description: 'Choir, orchestra and three student bands. Doors open half an hour early.',
    location: 'Assembly hall',
    startsAt: at(6, '18:30'),
    capacity: 1200,
    taken: 947,
  })
  add(7, {
    clubId: ids.club(1),
    title: 'Chess blitz tournament',
    location: 'Student lounge, block C',
    startsAt: at(8, '14:00'),
    capacity: 16,
    taken: 16,
  })
  add(8, {
    clubId: ids.club(1),
    title: 'Reading in the park',
    location: 'First President Park, north gate',
    startsAt: at(9, '12:00'),
    capacity: 25,
    taken: 9,
    cancelled: true,
  })
  add(9, {
    clubId: ids.club(1),
    title: 'Moot court rehearsal',
    location: 'Room 118',
    startsAt: new Date(now.getTime() - 30 * 60_000).toISOString(),
    capacity: 22,
    taken: 22,
    waiting: 2,
    came: 14,
  })
  add(10, {
    clubId: ids.club(4),
    title: 'Photo walk in the old town',
    location: 'Metro Baikonur, exit 2',
    startsAt: at(-6, '11:00'),
    capacity: 20,
    taken: 18,
    came: 12,
    me: 'seat',
    myArrival: true,
  })
  add(11, {
    clubId: ids.club(1),
    title: 'English speaking practice',
    location: 'Room 204',
    startsAt: at(-13, '17:00'),
    capacity: 30,
    taken: 27,
    came: 21,
    me: 'seat',
  })

  return {
    users,
    clubs: [
      { id: ids.club(1), name: 'Debate Club', organizerIds: [ids.user(1), ids.user(2)] },
      { id: ids.club(2), name: 'Домбыра үйірмесі', organizerIds: [ids.user(1)] },
      { id: ids.club(3), name: 'Клуб программистов', organizerIds: [ids.user(2)] },
      { id: ids.club(4), name: 'Photography Society', organizerIds: [ids.user(12)] },
      {
        id: ids.club(5),
        name: 'International Students’ Research Association',
        organizerIds: [ids.user(13)],
      },
    ],
    events,
    registrations,
    sessionUserId: null,
    sequence: registrations.length + 100,
  }
}
