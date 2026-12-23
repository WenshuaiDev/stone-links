import { start } from '@/app/start'
import { deviceModule } from '@/features/device/module'
import { moduleA } from './module'

start([deviceModule, moduleA])
