/* The organizers' pages are downloaded when they are first needed, or a little before. They are
 * named here and not in routes.tsx, because Layout wants them too and routes.tsx imports Layout. */

// Two of the pages share this file. It goes with the main one, so that each of them is a single
// file: one fetched ahead can fail, and Safari won't ask again for what another file needs.
import '../pages/organize/attendees'

export const organize = () => import('../pages/organize/Organize')
export const eventForm = () => import('../pages/organize/EventFormPages')
export const attendancePage = () => import('../pages/organize/Attendance')
export const scan = () => import('../pages/scan/ScanPage')

/** So that an organizer's first tap finds the page there. */
export function fetchOrganizerPages() {
  // Silent: a page that didn't arrive is asked for again when it is opened.
  for (const load of [organize, eventForm, attendancePage, scan]) void load().catch(() => {})
}
