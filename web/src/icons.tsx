import {
  Baby, Briefcase, Car, Coins, Dumbbell, Gift, GraduationCap, Heart, House, Landmark, PawPrint, PiggyBank, Plane,
  Shield, Shirt, ShoppingCart, Tag, Ticket, Tv, Undo2, Utensils, Wifi, Wrench, Zap, type LucideIcon,
} from 'lucide-react'

export const categoryIcons: Record<string, [LucideIcon, string]> = {
  tag: [Tag, 'Etikett'], home: [House, 'Haus'], cart: [ShoppingCart, 'Einkauf'], car: [Car, 'Auto'],
  shield: [Shield, 'Schutz'], wifi: [Wifi, 'WLAN'], zap: [Zap, 'Strom'], ticket: [Ticket, 'Ticket'], tv: [Tv, 'Fernseher'],
  baby: [Baby, 'Kind'], heart: [Heart, 'Herz'], shirt: [Shirt, 'Kleidung'], utensils: [Utensils, 'Essen'],
  piggy: [PiggyBank, 'Sparschwein'], briefcase: [Briefcase, 'Arbeit'], coins: [Coins, 'Münzen'], undo: [Undo2, 'Rückgabe'],
  gift: [Gift, 'Geschenk'], plane: [Plane, 'Reise'], school: [GraduationCap, 'Schule'], paw: [PawPrint, 'Haustier'],
  wrench: [Wrench, 'Reparatur'], sport: [Dumbbell, 'Sport'], bank: [Landmark, 'Bank'],
}

export function CategoryIcon({ icon }: { icon?: string }) {
  const Icon = (categoryIcons[icon ?? 'tag'] ?? categoryIcons.tag)[0]
  return (
    <span className="cat-icon" aria-hidden>
      <Icon size={18} />
    </span>
  )
}
