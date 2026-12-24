# The idea

What problem SeatKZ solves, for whom, what people use today, and what is still only a belief.
How it is built is in [PLAN.md](PLAN.md), and what comes next in [ROADMAP.md](ROADMAP.md).

The links were read on 24 December 2026. A sentence without a link is a conclusion, not a
fact from a source.

## The problem

A student club has a room for 100 people and announces a talk. People sign up in a form or
in a chat, and three things go wrong:

1. **More people sign up than there are seats.** Google Forms can stop after a number of
   answers since [January 2026](https://workspaceupdates.googleblog.com/2026/01/forms-stop-collecting-responses.html),
   but its help page says: "If multiple people respond at the exact same time, the form
   accepts responses regardless of the response limit"
   ([Google](https://support.google.com/docs/answer/139706?hl=en)).
2. **Some of them don't come, while others were turned away.** A form has no way to give a
   seat back, and nobody to pass it on to.
3. **Afterwards nobody knows who came,** so the next event is planned by guessing.

SeatKZ answers with one loop: a limited number of seats, a waitlist that moves by itself, a
reminder with an "I can't come" button, and a ticket that is scanned at the door.

### How big is it?

There is no good independent figure for student events. What there is:

- PheedLoop, a company that sells check-in software, looked at more than 1,000 events of its
  customers. At the typical free event about 28% of the expected people never checked in, at
  a paid one about 17% ([report](https://pheedloop.com/blog/event-data-lab-report-5)). Most
  of those events are not like a club evening.
- Organizers of free events who give a number for their own say 25 to 30%, 50%
  ([Eventbrite, 2021](https://web.archive.org/web/2022/https://www.eventbrite.co.uk/blog/how-to-manage-attendance-free-events-ds00/)),
  and 45 to 65% ([a Python meetup, 2015](https://www.python.org/pipermail/group-organizers/2015-June/000369.html)).
- Reminders work in health care: with them 15% of appointments were missed, without them 21%,
  and several reminders worked better than one
  ([21 trials, 2016](https://europepmc.org/article/MED/27798006)). Nobody seems to have
  tested it on free student events.
- No source describes the third problem as a complaint. That organizers want to know who came
  is a guess the first club has to confirm.

### Who has it?

Kazakhstan has 678,100 students at 116 universities
([Bureau of National Statistics](https://stat.gov.kz/ru/news/vysshee-i-poscclevuzovskoe-obrazovanie-v-respublike-kazakhstan-/)),
and many clubs: Nazarbayev University counts
[120](https://prev.nu.edu.kz/en/campus/student-life/student-clubs), Astana IT University
[more than 30](https://astanait.edu.kz/en/student-clubs/).

That is not the market. SeatKZ fits small and middle-sized events where the room is the
limit: talks, workshops, film and game nights, meetups. It doesn't fit a hackathon with teams
and applications. The first goal is one club.

## What people use today

Among the public announcements of Kazakh universities and clubs that could be found, most
linked to a Google Form, some to a page of their own, and one to Luma. None mentioned a
waitlist. This is a small sample, because Instagram and WhatsApp can't be searched.

| Product | What it does well | What is missing here | When it is the better choice |
|---|---|---|---|
| Google Forms | Free, and everybody knows it | A limit that holds in a rush, a waitlist, a way to give a seat back, the door | One talk where a few people too many don't matter |
| [Luma](https://help.luma.com/p/waitlist) | Free and polished, reminders, scanning at the door, Russian | A freed seat goes to nobody until the host approves someone by hand. No Kazakh | Open events with an organizer who wants to choose from the list |
| [Eventbrite](https://support.eventbrite.com/hc/en-us/articles/34864624702610-How-to-set-up-an-event-waitlist) | Free for free events. Offers a freed seat to the next person, who has a set time to take it | Works by e-mail. No Russian or Kazakh found | People who read their e-mail, and English is fine |
| [Meetup](https://help.meetup.com/hc/en-us/articles/41229648295181-How-to-Join-an-Event-Waitlist-on-Meetup) | The waitlist moves by itself | Members who pay go first, "before all other waitlisted members". The free plan allows [10 people at an event](https://help.meetup.com/hc/en-us/articles/40507261509645-Can-I-organize-a-Meetup-group-for-free) | A club that pays and wants to be found by strangers |
| [Docker Event Bot](https://dockerbot.app/ru/) | Free Telegram bot with a limit, a waitlist that moves by itself, and reminders | The door. Kazakh | A club that lives in one Telegram group |
| [KBTU App](https://github.com/SOWcd/KBTUapp) | A student's Telegram app for one university: limit, waitlist that moves by itself, reminder, tickets, three languages | Other universities: it is made for KBTU, and running a copy needs the author's permission | Any club at KBTU |

So no part of SeatKZ is new. Among the products looked at, none offers the whole loop, free,
to any club in Kazakhstan, with the messages where students chat. KBTU App comes closest and
shows that the idea is worth something: another student had it too.

## What is different

- **One Telegram account, one seat.** With only a name and an e-mail address, one person can
  take two seats.
- **The seat moves at once.** The first in line gets it the moment someone cancels, with a
  message that has the ticket and a way to say no. Nobody has to approve it, and nobody can
  pay to be first.
- **It holds in a rush, and that can be checked.** 500 students for 100 seats, with the test
  and its results in the repository. This sets it apart from a form. There is no sign that
  the dedicated products overbook.

What is not better: the interface is only in English so far, while 65.6% of the students in
Kazakhstan study in Kazakh and 24.8% in Russian (statistics above). Luma has Russian, KBTU
App all three.

## What nobody has proven yet

| Belief | Why it may be wrong | How the first club tests it |
|---|---|---|
| Students will log in with Telegram | In a [2024 report](https://kapital.kz/tehnology/141342/kakimi-socsetyami-i-messendzherami-polzuetsya-molodezh-v-kazahstane.html) on young people aged 14 to 28, 24.6% use Telegram, 89.4% WhatsApp and 79.8% Instagram. There is no figure for students | A poll in the club's own channel before the event. Then: how many opened the link, logged in, got a seat |
| The events fill up | If not, the limit and the waitlist solve nothing | Count the events that reach their limit, and the people in line |
| The reminder and its button save seats | The evidence is from clinics, where people need the appointment | Compare who came with the club's last event. Count the "I can't come" presses |
| Someone who moves up reads the message in time | They may be asleep, or have muted the bot | Of those who moved up, how many came? |
| Scanning is quicker than a list | Phones die, the light is bad, the connection is slow | Stand at the door and take the time |

Two events can't prove that a reminder works. To tell 30% of empty seats from 20% takes about
290 registrations with it and 290 without. One club can report its own numbers honestly, and
no more than that.

## The first club

**Whom to ask:** the event organizers of five to eight clubs at the owner's own university.
Choose one that has an event at least every month, a room that fills up, a Telegram channel,
and members for whom English is fine.

**Ask before showing anything,** and about the past, not about opinions:

1. How did people sign up for your last event? Can I see the form?
2. How many seats, how many sign-ups, how many came?
3. Was anyone turned away? What happened to the seats of those who didn't come?
4. How did you check people at the door?
5. What did the university want from you before the event: a request, a list, IDs?
6. Which app do your members really read?

**Then ask for a date**: one real event, with SeatKZ. Be at the door that evening, try the
scanner in that room beforehand, and bring a printed list in case everything fails.

**After two events:**

- *Go on* if the organizer publishes the third one without being asked.
- *Change something first* if more than two in ten can't or won't use Telegram, or if the
  events never fill up.
- *Stop* if the organizer goes back to a form, or if five clubs in a row say that seats,
  empty chairs and the door are no problem.

The numbers are a proposal. Fixing them beforehand is what matters.

## Risks

- **Where the data may live.** The law of Kazakhstan wants personal data stored in Kazakhstan
  ([article 12](https://old.adilet.zan.kz/rus/docs/Z1300000094)), and the prepared server is
  in Frankfurt. This has to be settled before the first real event:
  [ROADMAP.md](ROADMAP.md#before-the-first-real-event).
- **One app for everything.** Login, messages and tickets depend on Telegram. On 13 August
  2026 it could hardly be reached in Kazakhstan for part of the day
  ([Tengrinews](https://tengrinews.kz/kazakhstan_news/kazahtelekom-obyyasnil-sboy-v-rabote-telegram-v-kazahstane-606104/)).
  The website and the door's list keep working for whoever is logged in.
- **Rules about messengers.** Since 22 December 2026, staff of state organisations may not use
  foreign messengers for official information. Private use is not restricted
  ([Tengrinews](https://tengrinews.kz/kazakhstan_news/uchitelyam-zapretili-polzovatsya-whatsapp-otvet-ministerstva-615756/)).
  A club run by students is the safer first partner than a university office.
- **One person** builds and runs it, beside studying.
