import { ConnectionCard } from './alerts/ConnectionCard'
import { OwnRules } from './alerts/OwnRules'

// The panel's own alerts first: they need one connection and nothing else.
// The rules an operator writes come after them, with the channels and the
// history that belong to those rules alone.
export default function AlertSettings() {
  return (
    <div className="mt-4 space-y-6">
      <ConnectionCard />
      <OwnRules />
    </div>
  )
}
