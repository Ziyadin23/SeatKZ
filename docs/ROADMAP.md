# What comes next

The first version does what [PLAN.md](PLAN.md) describes, but it is not live and no club has
used it. This page lists what is worth doing after it, in order, and what isn't.

Why the product exists, and which beliefs behind it are still untested, is in
[IDEA.md](IDEA.md). The links were read on 24 December 2026. A sentence without a link is a
conclusion or an estimate.

Sizes: **small** is a few files. **Medium** is a new table or a new screen. **Large** changes
how a part works.

## Before the first real event

### 1. The students' data

This is one student's reading of the law, not legal advice. The questions belong to the
university's lawyer or student office, in writing.

- **Who is responsible?** The consent of a student has to name the operator, with their
  business or personal identification number
  ([law on personal data](https://old.adilet.zan.kz/rus/docs/Z1300000094), article 8). A
  student who runs the service privately would have to publish their own. The better operator is the
  university, or a club that is a registered organisation.
- **Where is the data?** The same law, article 12, wants it stored in Kazakhstan, and has no
  exception for small services. The prepared server is in Frankfurt. The ministry
  [said in October 2026](https://lsm.kz/vopros-bezopasnosti-gde-khraniatsia-personalnye-dannye-kazakhstantsev)
  that the data must be in databases in Kazakhstan, and that servers abroad are not forbidden
  as such. A [lawyer](https://bluescreen.kz/dannye-doma-a-servis-za-granicey-chto-na-samom-dele-trebuet-zakon-o-lokalizacii/)
  sums it up: an up-to-date copy has to be in the country. With the only database in
  Frankfurt, that isn't met.
- **What do students agree to?** Before the first registration, on the website and in the bot:
  what is stored, why, who sees it, for how long, that messages go through Telegram's servers
  abroad, and that the waitlist decides by itself (articles 8, 16 and 19-1). A privacy page in
  the languages they read. [Telegram's rules for bots](https://telegram.org/tos/bot-developers)
  ask for most of this too.
- **How do they leave?** "Delete my account", and an end date for old registrations, for
  example six months after the event. Today both are kept for ever.
- **Under 18?** The law speaks of a legal representative and gives no age. Until somebody
  qualified has answered: 18 and over.

The privacy page, the consent and the deletion are **medium**, and can only be written when
the operator is known.

Moving to Kazakhstan is **medium** too. A server with 2 GB costs from
[4,800 ₸ a month](https://hoster.kz/cloud/vps/), about half of the AWS plan. The containers
and images stay the same. Four things come from AWS and need a replacement: the secrets, the way a
deployment reaches the server, the place for backups, and the alarm. AWS is part of the plan
because it is worth learning. Both can be had: a public demo on AWS with invented people, and
the club's events on a server in Kazakhstan.

### 2. Proof on the real server

| What | Why | Size |
|---|---|---|
| Run the load test there, on a second server that is deleted afterwards | Every number so far is from a laptop. The disk decides how fast seats are given out, and the server has another one | small |
| Include the login in that test | 500 students who open a link at once also log in at once. At Stanford, [the login](https://stanforddaily.com/2022/01/31/why-does-axess-crash-during-course-enrollment/) broke the course registration, not the seats. On the laptop, with a stand-in for Telegram, 500 were logged in and registered [in 1.6 seconds](LOAD_TEST.md#with-the-login) | small |
| Restore a backup every week, automatically, and raise an alarm if it fails | In 2017 GitLab [needed its dumps and found the bucket empty](https://about.gitlab.com/blog/2017/02/10/postmortem-of-database-outage-of-january-31/). Today a restore is only tried by hand | medium |
| Alarms: the site doesn't answer, the disk fills up, the oldest unsent message gets old, too many errors | Today there is one for missing backups and one for costs. Up to 10 are [free](https://aws.amazon.com/cloudwatch/pricing/) | medium |
| The scanner and the login on real phones, inside Telegram's own browser, in a dark room | Only a simulated phone has been used | small |

## After the first club

Ranked by what looks most useful now. The first club's answers should change this order.

| | What | For whom | Size | How to tell that it helped |
|---|---|---|---|---|
| 1 | Link previews | organizers, students | small | Registrations that come through shared links |
| 2 | Questions at sign-up, and the list as a file | organizers | medium | Clubs stop running a form beside SeatKZ |
| 3 | A second reminder, two or three hours before | the waitlist | small | Seats given back after it, and used |
| 4 | Russian, then Kazakh | students | medium | The language people choose |
| 5 | Who came, over several events, and giving away empty seats at the door | organizers, the waitlist | medium | Empty chairs at the start |
| 6 | Add to calendar | students | small | How often it is used |
| 7 | Copy an event | organizers | small | Events made that way |
| 8 | A way in without Telegram | students who don't use it | large | People who opened the link and gave up |
| 9 | The door without a connection | organizers | large | Only after a venue where it failed |

1. **Link previews.** Students see events in channels and chats. The event's page has a button for
   passing it on, but every link shows the same general text there. The API would answer link
   previews with the event's title, date and place. The page also has the link that opens the
   event in the bot, because a bot [can't write to people first](https://core.telegram.org/bots):
   a post in a channel has to lead into it.
2. **Questions and a file.** To let visitors in, Nazarbayev University's security asks for the
   [name as in the ID](https://campussecurity.nu.edu.kz/access_request_form). Telegram names are
   nicknames. One or two questions per event, asked after the seat is taken so that nobody
   loses it while typing. In the file, answers that start with `=` have to be escaped, or
   a spreadsheet runs them as formulas.
3. **Second reminder.** In a trial with 54,066 patients, 4.4% missed their appointment with two
   reminders and 5.3% with only the one the day before
   ([2018](https://europepmc.org/article/MED/30130032)). Luma sends one a day and one an hour
   before ([help](https://help.luma.com/p/update-to-reminders-on-luma)). Two or three hours
   leave the next person time to get there.
4. **Languages.** 65.6% of students study in Kazakh and 24.8% in Russian
   ([statistics](https://stat.gov.kz/ru/news/vysshee-i-poscclevuzovskoe-obrazovanie-v-respublike-kazakhstan-/)).
   The API already answers with codes instead of sentences, so only the website and the bot
   change. Chrome on a computer writes Kazakh dates wrongly ("M12 25, Fri"), so the names of
   months and days have to be our own. Someone who speaks the language well has to read it.
   If the club writes in Russian or Kazakh, this comes first.
5. **Empty seats at the door.** Registration closes when the event starts, so a student who
   waits outside can't get the seat of someone who didn't come. A button at the door would
   hand it on, through `internal/booking` like everything else. First decide what happens when
   the late student arrives after all.
6. **Calendar.** A file for phones that open it, and a link for Google Calendar.
7. **Copy.** The same talk every Thursday, without typing it again.
8. **Without Telegram.** Only if more than two in ten students can't or won't use it. The
   university account would be the best second login. It needs a second way to send messages,
   and a rule for one person with two accounts, because "one seat each" depends on it.
9. **Offline door.** Load the list before the event, check it on the phone, send the scans
   later. Two phones without a connection can't see each other's scans, so one phone per door.
   Until then: a printed list.

**Smaller things:** ask people before they become an organizer of a club. Say on the website
that a student has blocked the bot. One question to those who came: how was it, 1 to 5.

## When it grows

Each has a sign that says it is time. None is needed for one club.

| What | When | Why, and what it changes |
|---|---|---|
| Limit how often one account can write | A script annoys someone | One account can't get two seats, but it can keep an event's line busy. A counter per account, not per address, because a campus shares addresses |
| "You got a seat" goes before reminders | Thousands of reminders in one evening | At 25 messages a second, 1,000 reminders take 40 seconds, and the good news waits behind them |
| Give out seats for the whole line in one transaction | More than about 3,000 people press at one instant, or the server's disk is slow | Most of the time per student is one wait for the disk. Sharing it could make the line about two and a half times faster, by estimate. If one person fails, the others must not |
| Lose minutes instead of an hour | A lost hour of registrations would hurt | PostgreSQL can [send its log away](https://www.postgresql.org/docs/17/continuous-archiving.html) as it is written. After that a managed database, for about $17 a month more |
| Keep old versions of backups | Now, if you like | The server can't delete a backup, but it can overwrite one |
| The notifier reports what it has sent | Redis has lost data once | A message counts as handed over when Redis has it. If Redis loses its disk, those messages are gone. Seats are not affected |
| Registration opens at a set time | A club has a real rush, and wants it | Everybody who presses in the first two minutes would be put in line in random order, so that a script gains nothing. In [one study](https://ideas.repec.org/a/eee/ecanpo/v40y2010i2p229-248.html) people found first come, first served fair and a random choice not |

A second server would keep the seats right, because the lock is in the database. It would split
the line in the program, the pace of the messages and the bot, which all count on being the
only one.

## Considered, and not planned

| What | Why not |
|---|---|
| Deposits, or a fine for not coming | Payments are left out on purpose. In a [Danish trial](https://europepmc.org/article/MED/29654019) a fine of €34 changed nothing: 5% missed their appointment with it and without it |
| Banning people who didn't come | A club can't judge who was ill |
| Taking the seat from whoever doesn't answer "Are you coming?" | They would find out at the door. There is no evidence that it helps at free events |
| A setting for extra seats, because some never come | A higher limit does the same. King's College London [does this and says so](https://www.kcl.ac.uk/assets/careers/faqs-policies/Non-attendance-policy.pdf) |
| Tickets in Apple's or Google's wallet | [99 USD a year](https://developer.apple.com/programs/whats-included/) at Apple, for a picture that is already in the chat |
| QR codes that are signed or change every few seconds | The code is a long random number, the events are free, and the door sees the name |
| Markup for Google's event search | It is [not offered in Kazakhstan](https://developers.google.com/search/docs/appearance/structured-data/event?hl=en) |
| Sending by SMS | It costs money for every message |
| Kubernetes, Prometheus, a second server | One person looks after one server with 2 GB. Logs, a few alarms and a tested backup are enough |
| Counting seats in Redis, one row per seat, a queue that answers later | [PLAN.md](PLAN.md#why-not-something-else) has the reasons |
