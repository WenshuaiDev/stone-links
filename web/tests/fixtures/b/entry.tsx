import { start } from '@/app/start'
import { deviceModule } from '@/features/device/module'
import { moduleB } from './module'

start([deviceModule, moduleB])
